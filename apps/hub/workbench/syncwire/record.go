package syncwire

// Identity is scoped to one invitation and branch. The opaque keys are only
// for correlation, never for addressing resources or authorizing actions.
type Identity struct {
	Turn, Attempt, Item uint64
}

// Result contains bounded business facts, not raw tool I/O or rendering hints.
// Presence bits preserve zero-valued exit codes and counters.
type Result struct {
	BodyCRC                      uint32 // IEEE CRC32 for comparing streamed text with the final long body
	TotalBytes                   uint32
	Phase, Outcome, Tool, Effect string
	Failed, Truncated            bool
	Child                        uint64
	HasExit                      bool
	Exit                         int64
	HasChanges                   bool
	Added, Removed               uint64
	HasUsage                     bool
	Input, Output                uint64
}

const (
	OpRecords byte = 0x1a
	extra     byte = 0x40
)

var phases = []string{"", "commentary", "partial_answer", "final_answer"}
var outcomes = []string{"", "completed", "failed", "cancelled", "interrupted", "waiting"}
var tools = []string{"", "command", "read", "edit", "search", "subagent", "todo", "skill", "other"}
var effects = []string{"", "read", "write", "none", "execute", "network", "unknown"}

func (f Fact) attributes(prev Identity) uint16 {
	var mask uint16
	for i, yes := range [...]bool{
		f.ID.Turn != prev.Turn, f.ID.Attempt != prev.Attempt, f.ID.Item != prev.Item,
		f.Result.Failed, f.Result.Truncated, f.Result.Phase != "", f.Result.Outcome != "",
		f.Result.Tool != "", f.Result.Effect != "", f.Result.Child != 0, f.Result.HasExit,
		f.Result.HasChanges, f.Result.HasUsage, f.Result.TotalBytes != 0,
	} {
		if yes {
			mask |= 1 << i
		}
	}
	return mask
}

func validAttributes(kind string, m uint16) bool {
	var allowed uint16 = 7
	switch kind {
	case "input", "error":
		allowed |= 1 << 4
	case "message", "message_delta":
		allowed |= 1<<4 | 1<<5
	case "completed":
		allowed |= 1<<6 | 1<<12
	case "execution_activity":
		allowed |= 1<<4 | 1<<8
	case "tool_start", "tool_end":
		allowed |= 1<<7 | 1<<8 | 1<<9
		if kind == "tool_end" {
			allowed |= 1<<3 | 1<<10 | 1<<11
		}
	}
	if (kind == "message" || kind == "input") && m&16 != 0 {
		allowed |= 1 << 13
	}
	return m&^allowed == 0
}

func (w *writer) enum(values []string, value string) {
	n := index(values, value)
	if n <= 0 {
		w.bad = true
		return
	}
	w.b = AppendU8(w.b, byte(n))
}

func (w *writer) attributes(f Fact, m uint16) {
	if !validAttributes(f.Kind, m) {
		w.bad = true
		return
	}
	w.b = AppendU16(w.b, m)
	for i, id := range [...]uint64{f.ID.Turn, f.ID.Attempt, f.ID.Item} {
		if m&(1<<i) != 0 {
			w.b = AppendU64(w.b, id)
		}
	}
	v := f.Result
	if v.Phase != "" {
		w.enum(phases, v.Phase)
	}
	if v.Outcome != "" {
		w.enum(outcomes, v.Outcome)
	}
	if v.Tool != "" {
		w.enum(tools, v.Tool)
	}
	if v.Effect != "" {
		w.enum(effects, v.Effect)
	}
	if v.Child != 0 {
		w.b = AppendU64(w.b, v.Child)
	}
	if v.HasExit {
		w.b = AppendSigned(w.b, v.Exit)
	}
	if v.HasChanges {
		w.b = AppendNum(w.b, v.Added)
		w.b = AppendNum(w.b, v.Removed)
	}
	if v.HasUsage {
		w.b = AppendNum(w.b, v.Input)
		w.b = AppendNum(w.b, v.Output)
	}
	if v.TotalBytes != 0 {
		if v.TotalBytes <= 4096 {
			w.bad = true
		}
		w.b = AppendU32(w.b, v.TotalBytes)
		w.b = AppendU32(w.b, v.BodyCRC)
	}
}

func (r *reader) enum(values []string) string {
	n := r.u8(byte(len(values) - 1))
	if n == 0 {
		r.bad = true
	}
	return values[n]
}
func (r *reader) num() uint64 {
	n, ok := r.Num()
	if !ok {
		r.bad = true
	}
	return n
}
func (r *reader) attributes(f *Fact) {
	m, ok := r.U16()
	if !ok || m == 0 || !validAttributes(f.Kind, m) {
		r.bad = true
		return
	}
	prev := f.ID
	if m&1 != 0 {
		f.ID.Turn = r.u64()
	}
	if m&2 != 0 {
		f.ID.Attempt = r.u64()
	}
	if m&4 != 0 {
		f.ID.Item = r.u64()
	}
	v := &f.Result

	v.Failed = m&8 != 0
	v.Truncated = m&16 != 0
	if m&32 != 0 {
		v.Phase = r.enum(phases)
	}
	if m&64 != 0 {
		v.Outcome = r.enum(outcomes)
	}
	if m&128 != 0 {
		v.Tool = r.enum(tools)
	}
	if m&256 != 0 {
		v.Effect = r.enum(effects)
	}
	if m&512 != 0 {
		v.Child = r.u64()
	}
	if m&1024 != 0 {
		v.HasExit = true
		v.Exit, ok = r.Signed()
		if !ok {
			r.bad = true
		}
	}
	if m&2048 != 0 {
		v.HasChanges = true
		v.Added = r.num()
		v.Removed = r.num()
	}
	if m&4096 != 0 {
		v.HasUsage = true
		v.Input = r.num()
		v.Output = r.num()
	}
	if m&8192 != 0 {
		total, ok := r.U32()
		if !ok || total <= 4096 {
			r.bad = true
		}
		v.TotalBytes = total
		v.BodyCRC, ok = r.U32()
		if !ok {
			r.bad = true
		}
	}
	if f.attributes(prev) != m {
		r.bad = true
	}
}
