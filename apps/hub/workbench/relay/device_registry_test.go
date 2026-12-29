package relay

import "testing"

func TestDeviceRegistryPairRotateRevokeAndTranscript(t *testing.T) {
	reg := NewDeviceRegistry()
	offer1 := reg.CurrentOffer().Code

	dev1, tok1, err := reg.Pair(offer1, "iPhone 16", DeviceScopeMobile)
	if err != nil {
		t.Fatalf("Pair dev1: %v", err)
	}
	if dev1.AllowDesktopControl {
		t.Fatal("newly paired device must default AllowDesktopControl=false")
	}

	// Reusing old offer after scan must fail (auto-rotated).
	if _, _, err := reg.Pair(offer1, "Replay", DeviceScopeMobile); err == nil {
		t.Fatal("expected reused offer to fail")
	}

	// Pair second device with rotated offer.
	dev2, tok2, err := reg.Pair(reg.CurrentOffer().Code, "iPad", DeviceScopeMobile)
	if err != nil {
		t.Fatalf("Pair dev2: %v", err)
	}

	// Revoking dev1 must not affect dev2.
	if err := reg.Revoke(dev1.ID); err != nil {
		t.Fatalf("Revoke dev1: %v", err)
	}
	if _, err := reg.Authorize(dev1.ID, tok1); err == nil {
		t.Fatal("expected revoked dev1 authorization to fail")
	}
	if _, err := reg.Authorize(dev2.ID, tok2); err != nil {
		t.Fatalf("expected dev2 still authorized: %v", err)
	}
	if active := reg.List(false); len(active) != 1 || active[0].ID != dev2.ID {
		t.Fatalf("expected only dev2 active, got %+v", active)
	}

	// E2EE v2 transcript digest changes across transport (prevents cross-transport replay).
	tDirect := DeriveE2EETranscriptDigest([]byte("hp"), []byte("cp"), []byte("nc"), "direct", "")
	tRelay := DeriveE2EETranscriptDigest([]byte("hp"), []byte("cp"), []byte("nc"), "relay", "relay.local")
	if tDirect == tRelay {
		t.Fatal("expected transcript digest to bind transport")
	}
}
