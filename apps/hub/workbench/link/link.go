// Package link describes the path selected by the host. A peer can negotiate
// codecs, never the trust boundary or the cost policy of the underlying path.
package link

type Path uint8

const (
	Direct Path = iota
	Unix
	Loopback
	LAN
	Relay
)

// Compress avoids spending CPU on short local links. Framing, authentication,
// size limits and flow control are independent of compression.
func (p Path) Compress() bool { return p == LAN || p == Relay }
