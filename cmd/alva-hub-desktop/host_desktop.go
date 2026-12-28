//go:build desktop

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare/hubadapter"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/harness/coding"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

// Only the socket pathname appears in hc metadata. Credentials, explicit CLI
// environment and model configuration travel on the private control socket.
type hostProfile struct {
	Forward                                                           map[string]string
	Calls                                                             coding.Calls
	Directory, Engine, Endpoint, Model, APIKey, Git, Home, Path, Temp string
	Kind                                                              provider.Kind
	External                                                          []bootstrap.ExternalEngine
	GitApproved, Changes, Images                                      bool
	Share                                                             relay.Config
	Build                                                             int64 // desktop wire revision, independent of executable mtime
	Launcher                                                          [32]byte
	forceLegacyRestart                                                bool
}

func readProfile(b []byte) (hostProfile, error) {
	var p hostProfile
	if len(b) > 4<<20 || gob.NewDecoder(bytes.NewReader(b)).Decode(&p) != nil || !filepath.IsAbs(p.Directory) || !filepath.IsAbs(p.Home) {
		return p, errors.New("invalid Hub profile")
	}
	return p, nil
}

type hostDeps struct {
	newHubCore       func(string) (string, error)
	openApp          func(context.Context, hostProfile) (*bootstrap.Application, error)
	startAutomations func(*bootstrap.Application) error
	sweepUnparked    func(context.Context, string) error
}

func defaultHostDeps() hostDeps {
	return hostDeps{
		newHubCore: func(dir string) (string, error) {
			core, err := NewHubCore(dir)
			if err != nil {
				return "", err
			}
			return core.Socket(), nil
		},
		openApp: func(ctx context.Context, p hostProfile) (*bootstrap.Application, error) {
			return bootstrap.Open(ctx, bootstrap.Config{Calls: p.Calls, OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings, DataDirectory: p.Directory, DefaultEngine: p.Engine, ProviderKind: p.Kind, Provider: provider.Config{Endpoint: p.Endpoint, Model: p.Model, APIKey: p.APIKey}, External: p.External, ImageCapable: p.Images, GitExecutable: p.Git, GitHostAccessApproved: p.GitApproved, TurnChanges: p.Changes, LocalEngines: true, WorkspaceFeatures: true})
		},
		startAutomations: func(app *bootstrap.Application) error {
			if app != nil && app.Service != nil {
				if app.Service.Automations != nil {
					if err := app.Service.Automations.Start(); err != nil {
						return err
					}
				}
				if app.Service.BotTriggers != nil {
					if err := app.Service.BotTriggers.Start(); err != nil {
						return err
					}
				}
			}
			return nil
		},
		sweepUnparked: func(ctx context.Context, dir string) error {
			return workbench.SweepUnparked(ctx, dir)
		},
	}
}

var (
	hostUnsetEnv    = []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"}
	hostForwardKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "SSH_AUTH_SOCK", "GIT_SSH_COMMAND"}
	hostSetEnvKeys  = append([]string{"HOME", "PATH", "TMPDIR"}, hostForwardKeys...)
)

type savedEnvVar struct {
	key   string
	value string
	set   bool
}

func snapshotHostEnv() []savedEnvVar {
	saved := make([]savedEnvVar, 0, len(hostUnsetEnv)+len(hostSetEnvKeys))
	for _, key := range hostUnsetEnv {
		value, set := os.LookupEnv(key)
		saved = append(saved, savedEnvVar{key: key, value: value, set: set})
	}
	for _, key := range hostSetEnvKeys {
		value, set := os.LookupEnv(key)
		saved = append(saved, savedEnvVar{key: key, value: value, set: set})
	}
	return saved
}

func restoreHostEnv(saved []savedEnvVar) {
	for _, item := range saved {
		if item.set {
			_ = os.Setenv(item.key, item.value)
		} else {
			_ = os.Unsetenv(item.key)
		}
	}
}

func launcherEnv() map[string]string {
	values := map[string]string{}
	for _, key := range hostForwardKeys {
		if value, ok := os.LookupEnv(key); ok {
			values[key] = value
		}
	}
	return values
}

func applyHostEnv(p hostProfile) error {
	for _, key := range hostForwardKeys {
		if value, ok := p.Forward[key]; ok {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		} else if err := os.Unsetenv(key); err != nil {
			return err
		}
	}
	// The core uses an isolated HOME. Restore the desktop's ordinary CLI
	// discovery roots only in this dedicated backend, before opening services.
	for _, name := range hostUnsetEnv {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	for _, pair := range []struct{ key, value string }{
		{"HOME", p.Home},
		{"PATH", p.Path},
		{"TMPDIR", p.Temp},
	} {
		if err := os.Setenv(pair.key, pair.value); err != nil {
			return err
		}
	}
	return nil
}

func hostMode(ctx context.Context, path string) error {
	return serveHostMode(ctx, path, defaultHostDeps())
}

func serveHostMode(ctx context.Context, path string, deps hostDeps) error {
	root := filepath.Dir(path)
	if !filepath.IsAbs(path) || filepath.Base(path) != "hub.sock" || !strings.HasPrefix(filepath.Base(root), "alva-hc-") || privatefs.CheckDir(root) != nil {
		return errors.New("invalid private Hub socket")
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	return desktopapi.Serve(ctx, ln, hostOpener(path, deps))
}

func hostOpener(path string, deps hostDeps) func(context.Context, []byte) (*desktopapi.Owner, error) {
	return func(ctx context.Context, b []byte) (*desktopapi.Owner, error) {
		p, e := readProfile(b)
		if e != nil {
			return nil, e
		}
		savedEnv := snapshotHostEnv()
		envMutated := false
		ok := false
		defer func() {
			if !ok && envMutated {
				restoreHostEnv(savedEnv)
			}
		}()
		// Validate NewHubCore and socket identity before mutating process env.
		// If hc lives under the desktop's HOME/PATH (outside hc's isolated env),
		// retry under the profile env and roll back if validation or open fails.
		socket, coreErr := deps.newHubCore(p.Directory)
		if coreErr == nil && socket != path {
			return nil, errors.New("Hub profile mismatch")
		}
		if coreErr != nil && p.Home == os.Getenv("HOME") && p.Path == os.Getenv("PATH") {
			return nil, fmt.Errorf("Hub profile mismatch: %w", coreErr)
		}
		envMutated = true
		if e = applyHostEnv(p); e != nil {
			return nil, e
		}
		if coreErr != nil {
			socket, e = deps.newHubCore(p.Directory)
			if e != nil {
				return nil, fmt.Errorf("Hub profile mismatch: %w", e)
			}
			if socket != path {
				return nil, errors.New("Hub profile mismatch")
			}
		}
		closeApp := func(app *bootstrap.Application) {
			if app == nil {
				return
			}
			shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = app.Close(shutdown)
		}
		app, e := deps.openApp(ctx, p)
		if e != nil {
			closeApp(app)
			return nil, e
		}
		if e = deps.startAutomations(app); e != nil {
			closeApp(app)
			return nil, e
		}
		c := desktopapi.Local(app.Service)
		invites := &guishare.Manager{Owner: ctx, Service: hubadapter.Wrap(app.Service), Commands: app.RemoteCommands(), Config: p.Share}
		c.Invitations = invites
		c.Presentation = desktopapi.PresentationSource(c)
		ok = true
		return &desktopapi.Owner{
			Client: c,
			Close:  func(shutdown context.Context) error { invites.Close(); return app.Close(shutdown) },
			Compatible: func(next []byte) bool {
				n, e := readProfile(next)
				return e == nil && reflect.DeepEqual(p, n)
			},
			Retire: func(next []byte) error {
				n, e := readProfile(next)
				if e != nil || n.Directory != p.Directory || p.Launcher == [32]byte{} || n.Launcher != p.Launcher {
					return desktopapi.ErrIncompatible
				}
				inv, err := invites.Current(ctx)
				if err != nil {
					return err
				}
				if inv.ID != "" || c.Turns != nil && c.Turns.AnyActive() {
					return errors.New("后台仍有任务或分享，结束后重新打开以切换 Hub 版本或配置")
				}
				return nil
			},
			Retain: func(ctx context.Context, end desktopapi.LeaseEnd) bool {
				return retainDesktopHost(ctx, c, app, end)
			},
			OnLeaseEnd: func(end desktopapi.LeaseEnd, _ bool) {
				// A scheduler retaining the Hub does not grant terminal retention.
				if end == desktopapi.LeaseUnexpectedEOF && !desktopapi.ShouldRetainHost(c, end) && deps.sweepUnparked != nil {
					sweepCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					_ = deps.sweepUnparked(sweepCtx, p.Directory)
				}
			},
		}, nil
	}
}

// The transport protects active turns. Other reasons to keep this profile
// live belong to the installed services, including published invitations.
func retainDesktopHost(ctx context.Context, c *desktopapi.Client, work bootstrap.ScheduledWorkReader, end desktopapi.LeaseEnd) bool {
	if desktopapi.ShouldRetainHost(c, end) {
		return true
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if c.Invitations != nil {
		inv, err := c.Invitations.Current(probe)
		if err != nil || inv.ID != "" {
			return true
		}
	}
	scheduled, err := work.HasScheduledWork(probe)
	// A failed probe cannot establish that the owner is idle.
	return err != nil || scheduled
}

type hosted struct {
	mu     sync.Mutex
	closed bool
	attach func(context.Context) (*desktopapi.Lease, error)
	lease  *desktopapi.Lease
	core   *HubCore
	lock   *os.File
}

func (h *hosted) reconnect(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	_, err := h.lease.Client.Presentation.Read(probe, desktopapi.PresentationQuery{})
	cancel()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Never stop a live owner on an RPC timeout. Reuse the startup handshake
	// under our existing desktop.lock and spawn only on a missing/refused socket.
	next, err := h.attach(ctx)
	if err != nil {
		return err
	}
	return h.lease.Rebind(next)
}

func (h *hosted) close(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	defer h.lock.Close()
	keep, err := h.lease.Close(ctx)
	if err == nil && !keep {
		return h.core.Stop()
	}
	return err
}

func (h *hosted) restart(ctx context.Context) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	err := h.lease.Restart(ctx)
	if h.lease.Client.CanRestartHost() {
		return err
	}
	defer h.lock.Close()
	if err != nil {
		return err
	}
	return h.core.Stop()
}

func startHost(ctx context.Context, p hostProfile, lost func(error)) (*hosted, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return launchHost(ctx, p, exe, lost)
}
func launchHost(ctx context.Context, p hostProfile, exe string, lost func(error)) (*hosted, error) {
	return launchHostWith(ctx, p, exe, lost, NewHubCore)
}
func launchHostWith(ctx context.Context, p hostProfile, exe string, lost func(error), newHubCore func(string) (*HubCore, error)) (*hosted, error) {
	dir, err := privatefs.EnsureDir(p.Directory)
	if err != nil {
		return nil, err
	}
	p.Directory = dir
	_, err = os.Stat(exe)
	if err != nil {
		return nil, err
	}
	p.Build = desktopapi.ProtocolRevision
	p.Home, err = os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	p.Forward = launcherEnv()
	p.Path = os.Getenv("PATH")
	p.Temp = os.TempDir()
	core, err := newHubCore(dir)
	if err != nil {
		return nil, err
	}
	lock, err := lockDesktop(filepath.Join(dir, "hub-host", "desktop.lock"))
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			lock.Close()
		}
	}()
	h := &hosted{core: core, lock: lock}
	h.attach = func(ctx context.Context) (*desktopapi.Lease, error) { return attachHost(ctx, p, exe, lost, core, lock) }
	h.lease, err = h.attach(ctx)
	if err != nil {
		return nil, err
	}
	h.lease.Client.Reconnect = h.reconnect
	ok = true
	return h, nil
}

type hostCore interface {
	Socket() string
	Start(context.Context, string) error
	Stop() error
}

func attachHost(ctx context.Context, p hostProfile, exe string, lost func(error), core hostCore, lock *os.File) (*desktopapi.Lease, error) {
	var err error
	ok := false
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	path := core.Socket()
	// The private, exclusively locked file carries the restart capability
	// across UI exits. Never put it on a command line or in a public API.
	if _, e := lock.ReadAt(p.Launcher[:], 0); e != nil && !errors.Is(e, io.EOF) {
		return nil, e
	}
	attach := func() (*desktopapi.Lease, error) {
		var b bytes.Buffer
		if err := gob.NewEncoder(&b).Encode(p); err != nil {
			return nil, err
		}
		lease, e := desktopapi.Connect(ctx, path, b.Bytes(), lost)
		if e != nil {
			return nil, e
		}
		ok = true
		return lease, nil
	}
	if _, err = os.Lstat(path); err == nil {
		h, e := attach()
		switch {
		case errors.Is(e, desktopapi.ErrRetired):
			if err = core.Stop(); err != nil {
				return nil, err
			}
		case errors.Is(e, desktopapi.ErrIncompatible):
			if !p.forceLegacyRestart {
				return nil, errors.New("旧版后台 Hub 不支持自动切换。确认可中断旧任务后，用 --restart-retained-hub 重启此工作台后台")
			}
			if err = core.Stop(); err != nil {
				return nil, err
			}
			if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		case errors.Is(e, os.ErrNotExist):
		case errors.Is(e, syscall.ECONNREFUSED):
			if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		default:
			return h, e
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	rand.Read(p.Launcher[:])
	if _, err = lock.WriteAt(p.Launcher[:], 0); err != nil {
		return nil, err
	}
	if err = lock.Sync(); err != nil {
		return nil, err
	}
	if err = core.Start(ctx, exe); err != nil {
		return nil, err
	}
	defer func() {
		if !ok {
			_ = core.Stop()
		}
	}()
	for {
		h, e := attach()
		if !errors.Is(e, os.ErrNotExist) && !errors.Is(e, syscall.ECONNREFUSED) {
			return h, e
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(30 * time.Millisecond):
		}
	}
}
