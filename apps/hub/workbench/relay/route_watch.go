package relay

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	relayserver "github.com/QuincySx/Alva/apps/relay/server"
)

// RouteTier orders direct transport paths from shortest/cheapest to farthest.
type RouteTier uint8

const (
	TierLoopback RouteTier = iota
	TierLAN
	TierOverlay
)

// RankedEndpoint describes one locally detected private or overlay interface
// eligible for a direct TLS listener.
type RankedEndpoint struct {
	Interface string
	Addr      string // ip:port (or ip when port == 0)
	IP        netip.Addr
	Tier      RouteTier
	Label     string
}

var cgnatOverlayPrefix = netip.MustParsePrefix("100.64.0.0/10")

// ClassifyIP maps a canonical non-zone, non-4in6 IP address to its direct route
// tier. Public, multicast, link-local, and unspecified addresses are rejected.
func ClassifyIP(ip netip.Addr) (RouteTier, bool) {
	if !ip.IsValid() || ip.Zone() != "" || ip.Is4In6() {
		return 0, false
	}
	if ip.IsLoopback() {
		return TierLoopback, true
	}
	if ip.IsPrivate() {
		return TierLAN, true
	}
	if cgnatOverlayPrefix.Contains(ip) {
		return TierOverlay, true
	}
	return 0, false
}

func (t RouteTier) Label() string {
	switch t {
	case TierLoopback:
		return "本机直连"
	case TierLAN:
		return "局域网直连"
	case TierOverlay:
		return "私网直连"
	default:
		return "公网中继"
	}
}

func (t RouteTier) linkPath() link.Path {
	if t == TierLoopback {
		return link.Loopback
	}
	return link.LAN
}

// DiscoverPrivateEndpoints inspects active host network interfaces (without
// performing any network IO or external commands) and returns LAN and CGNAT/
// Tailscale overlay endpoints ordered strictly from shortest tier upward.
func DiscoverPrivateEndpoints(port uint16) []RankedEndpoint {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return rankInterfaces(ifaces, port)
}

func rankInterfaces(ifaces []net.Interface, port uint16) []RankedEndpoint {
	seen := map[netip.Addr]bool{}
	var out []RankedEndpoint
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			var ip net.IP
			switch v := raw.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			tier, ok := ClassifyIP(addr)
			if !ok || tier == TierLoopback || seen[addr] {
				continue
			}
			seen[addr] = true
			hostStr := addr.String()
			if port > 0 {
				hostStr = net.JoinHostPort(hostStr, strconv.Itoa(int(port)))
			}
			out = append(out, RankedEndpoint{
				Interface: iface.Name,
				Addr:      hostStr,
				IP:        addr,
				Tier:      tier,
				Label:     tier.Label(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tier != out[j].Tier {
			return out[i].Tier < out[j].Tier
		}
		if out[i].IP.Is6() != out[j].IP.Is6() {
			return !out[i].IP.Is6() // prefer IPv4 within the same tier
		}
		return out[i].IP.Less(out[j].IP)
	})
	return out
}

func activeHostIPs() map[netip.Addr]bool {
	out := map[netip.Addr]bool{
		netip.MustParseAddr("127.0.0.1"): true,
		netip.MustParseAddr("::1"):       true,
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			var ip net.IP
			switch v := raw.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if addr, ok := netip.AddrFromSlice(ip); ok {
				out[addr.Unmap()] = true
			}
		}
	}
	return out
}

func sortDirectListens(listens []string) []string {
	cp := append([]string(nil), listens...)
	sort.SliceStable(cp, func(i, j int) bool {
		ai, erri := netip.ParseAddrPort(cp[i])
		aj, errj := netip.ParseAddrPort(cp[j])
		if erri != nil || errj != nil {
			return cp[i] < cp[j]
		}
		ti, _ := ClassifyIP(ai.Addr())
		tj, _ := ClassifyIP(aj.Addr())
		if ti != tj {
			return ti < tj
		}
		if ai.Addr().Is6() != aj.Addr().Is6() {
			return !ai.Addr().Is6()
		}
		return ai.Addr().Less(aj.Addr())
	})
	return cp
}

type supervisedRoute struct {
	configured string // configured ip:port (may have port 0 initially)
	effective  string // concrete ip:port after first bind
	ip         netip.Addr
	tier       RouteTier
	stop       func()
}

// directSupervisor manages one or more tiered direct TLS listeners and reacts
// to host network interface changes (tearing down vanished-interface listeners
// and re-binding automatically when the interface comes back up).
type directSupervisor struct {
	c        *connector
	h        host
	secret   []byte
	interval time.Duration
	probeIPs func() map[netip.Addr]bool

	mu      sync.Mutex
	routes  []*supervisedRoute
	stopped bool
	cancel  context.CancelFunc
	done    chan struct{}
}

func (c *connector) startDirectRoutes(ctx context.Context, h host, secret []byte) (string, func(), error) {
	listens := c.directListens()
	if len(listens) == 0 {
		return "/", func() {}, nil
	}
	supCtx, cancel := context.WithCancel(ctx)
	sup := &directSupervisor{
		c:        c,
		h:        h,
		secret:   secret,
		interval: c.watchInterval,
		probeIPs: c.probeIPs,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	if sup.interval <= 0 {
		sup.interval = 3 * time.Second
	}
	if sup.probeIPs == nil {
		sup.probeIPs = activeHostIPs
	}

	var announced []string
	for i, listenAddr := range listens {
		ap, err := netip.ParseAddrPort(listenAddr)
		if err != nil {
			sup.closeAll()
			cancel()
			return "", nil, err
		}
		tier, _ := ClassifyIP(ap.Addr())
		route, stop, err := c.directAddr(supCtx, h, secret, listenAddr, tier.linkPath())
		if err != nil {
			// Primary listener must bind cleanly at startup; secondary tiers may
			// come online later when their interface (e.g. Tailscale/Wi-Fi) comes up.
			if i == 0 || ap.Port() == 0 {
				sup.closeAll()
				cancel()
				return "", nil, err
			}
			sup.routes = append(sup.routes, &supervisedRoute{
				configured: listenAddr,
				effective:  listenAddr,
				ip:         ap.Addr(),
				tier:       tier,
			})
			announced = append(announced, listenAddr)
			continue
		}
		boundAddr := strings.TrimPrefix(route, "/direct/")
		sup.routes = append(sup.routes, &supervisedRoute{
			configured: listenAddr,
			effective:  boundAddr,
			ip:         ap.Addr(),
			tier:       tier,
			stop:       stop,
		})
		announced = append(announced, boundAddr)
	}

	if len(announced) == 0 || len(announced) > relayserver.MaxDirectAuthorities {
		sup.closeAll()
		cancel()
		return "", nil, context.Canceled
	}
	path := "/direct/" + strings.Join(announced, ",")
	go sup.watch(supCtx)
	return path, sup.stop, nil
}

func (s *directSupervisor) watch(ctx context.Context) {
	defer close(s.done)
	tick := time.NewTicker(s.interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.closeAll()
			return
		case <-tick.C:
			s.reconcile(ctx)
		}
	}
}

func (s *directSupervisor) reconcile(ctx context.Context) {
	present := s.probeIPs()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || ctx.Err() != nil {
		return
	}
	for _, r := range s.routes {
		up := present[r.ip]
		if !up && r.stop != nil {
			stopFn := r.stop
			r.stop = nil
			// Stop outside lock? Hold quick close or release lock around stopFn.
			s.mu.Unlock()
			stopFn()
			s.mu.Lock()
			if s.stopped || ctx.Err() != nil {
				return
			}
			continue
		}
		if up && r.stop == nil {
			target := r.effective
			if target == "" {
				target = r.configured
			}
			_, stopFn, err := s.c.directAddr(ctx, s.h, s.secret, target, r.tier.linkPath())
			if err == nil {
				r.stop = stopFn
			}
		}
	}
}

func (s *directSupervisor) activeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.routes {
		if r.stop != nil {
			n++
		}
	}
	return n
}

func (s *directSupervisor) closeAll() {
	s.mu.Lock()
	s.stopped = true
	var stops []func()
	for _, r := range s.routes {
		if r.stop != nil {
			stops = append(stops, r.stop)
			r.stop = nil
		}
	}
	s.mu.Unlock()
	for _, fn := range stops {
		fn()
	}
}

func (s *directSupervisor) stop() {
	s.cancel()
	<-s.done
}
