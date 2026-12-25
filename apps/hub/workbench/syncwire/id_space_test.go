package syncwire

import (
	"math"
	"math/big"
	"testing"
)

// TestTypeIDSpace compares alternative numbering conventions without changing
// V1. Direction is already known to the endpoints, so it costs no payload bits.
func TestTypeIDSpace(t *testing.T) {
	for _, width := range []uint{8, 16, 32, 64} {
		all := new(big.Int).Lsh(big.NewInt(1), width)
		half := new(big.Int).Rsh(new(big.Int).Set(all), 1)
		both := new(big.Int).Lsh(new(big.Int).Set(all), 1)
		t.Logf("%2d bits: signed nonnegative=%s, full signed or unsigned=%s, two independent directions=%s (before reservations)", width, half, all, both)
	}
	var seen [256]bool
	var scoped [2][256]bool
	for n := -128; n <= 127; n++ {
		id := uint8(n + 128)
		if seen[id] || int(id)-128 != n {
			t.Fatal(n)
		}
		seen[id] = true
		for dir := range scoped {
			scoped[dir][id] = true
		}
	}
	for _, dir := range scoped {
		for _, ok := range dir {
			if !ok {
				t.Fatal("lost ID")
			}
		}
	}
	// Flipping the sign bit shifts signed order to unsigned order without
	// overflowing on MinInt64. Check actual V1 fixed-width round trips.
	const sign uint64 = 1 << 63
	var last uint64
	for i, x := range []int64{math.MinInt64, -2, -1, 0, 1, math.MaxInt64} {
		id := uint64(x) ^ sign
		r := Reader(AppendU64(nil, id))
		got, ok := r.U64()
		if !ok || int64(got^sign) != x || i > 0 && got <= last {
			t.Fatal(x, id)
		}
		last = got
	}
	if last != math.MaxUint64 {
		t.Fatal(last)
	}
}

func TestGUIOpcodeScopes(t *testing.T) {
	for _, g := range []GUI{{Type: "ready"}, {Type: "facts", Items: []Fact{{Kind: "completed", Seq: 1}}}, {Type: "state"}, {Type: "receipt", Seq: 1}} {
		frame, err := EncodeGUI(g)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = DecodeAction(frame); err == nil {
			t.Fatal("accepted notification as command", g.Type)
		}
	}
	for _, op := range commands {
		frame, err := EncodeAction(Action{Type: op, Seq: 1, Text: "hello", Handle: "test"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err = DecodeGUI(frame); err == nil {
			t.Fatal("accepted command as notification", op)
		}
	}
	// IDs may have signed aliases in a client. Wire lengths never use that mapping.
	r := Reader(AppendNum(nil, math.MaxUint64))
	if _, ok := r.Bytes(math.MaxUint64); ok {
		t.Fatal("out-of-range length accepted")
	}
}
