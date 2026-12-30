package desktopapi

import (
	"testing"
)

// Locked schema fingerprints for ProtocolRevision.
//
// If this test fails after adding/removing/renaming a desktopapi port method
// or modifying any positional-encoded struct field:
//  1. Decrement ProtocolRevision in pool.go (e.g., -2 -> -3) so old and new
//     desktop/Hub pairs never silently mis-dispatch methods under the same ID.
//  2. Verify welcome/Description handshake layout remains unchanged so older
//     and newer builds can still decode welcome.Problem cleanly.
//  3. Update lockedWireSchemaFingerprint below to match the new schema.
const (
	lockedProtocolRevision      int64  = -14
	lockedHandshakeFingerprint  string = "2007d6f4a6afb38e205322504c95c8ab5173b54206bbe721859aeacd1befae37"
	lockedWireSchemaFingerprint string = "8aa5e394f61a4dc95bc02fa9ecc68ff599f4b4d5166a9648d31ff24689d6b9b1"
)

func TestDesktopAPIProtocolRevisionAndSchemaFingerprint(t *testing.T) {
	if ProtocolRevision >= 0 {
		t.Fatalf("ProtocolRevision = %d, must be negative to avoid legacy timestamp collisions", ProtocolRevision)
	}
	if ProtocolRevision == -1 {
		t.Fatal("ProtocolRevision must not reuse the 2026.12.27 (-1) layout revision")
	}
	if ProtocolRevision != lockedProtocolRevision {
		t.Fatalf("ProtocolRevision = %d, locked = %d; update lockedProtocolRevision and lockedWireSchemaFingerprint together", ProtocolRevision, lockedProtocolRevision)
	}
	gotHandshake := HandshakeSchemaFingerprint()
	if gotHandshake != lockedHandshakeFingerprint {
		t.Fatalf("HandshakeSchemaFingerprint drifted:\n got: %s\nwant: %s\nChanging welcome/Description breaks cross-version Problem decoding!", gotHandshake, lockedHandshakeFingerprint)
	}
	gotWire := WireSchemaFingerprint()
	if gotWire != lockedWireSchemaFingerprint {
		t.Fatalf("WireSchemaFingerprint drifted under ProtocolRevision=%d:\n got: %s\nwant: %s\nDecrement ProtocolRevision in pool.go and update lockedWireSchemaFingerprint to prevent silent cross-version mis-dispatch.", ProtocolRevision, gotWire, lockedWireSchemaFingerprint)
	}
	if second := WireSchemaFingerprint(); second != gotWire {
		t.Fatalf("WireSchemaFingerprint is non-deterministic: %s != %s", second, gotWire)
	}
}
