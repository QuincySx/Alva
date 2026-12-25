package syncwire

// Data opcodes (including GUI) keep their original V1 layout. The high
// bits route opaque bodies without nesting a serialized object.
type Channel byte

const (
	Data            Channel = 0
	Stream          Channel = 0x40
	Frame           Channel = 0x80
	continuation    byte    = 0x20
	MaxFragmentBody         = 2 << 20
)

// WriteBody splits one bounded range or independent frame. The caller
// serializes messages and stops the connection on any partial write.
// The sink consumes each borrowed fragment before returning.
func WriteBody(channel Channel, kind byte, id uint64, body []byte, send func([]byte) bool) bool {
	if (channel != Stream && channel != Frame) || kind >= continuation || id == 0 || id > 1<<53-1 || len(body) == 0 || len(body) > MaxFragmentBody || send == nil {
		return false
	}
	header := AppendNum([]byte{Version, byte(channel) | kind}, id)
	buf := make([]byte, len(header), min(len(header)+len(body), MaxFrameBytes))
	copy(buf, header)
	for len(body) > 0 {
		n := min(len(body), MaxFrameBytes-len(header))
		buf[1] = header[1]
		if n < len(body) {
			buf[1] |= continuation
		}
		if !send(append(buf, body[:n]...)) {
			return false
		}
		body = body[n:]
	}
	return true
}
