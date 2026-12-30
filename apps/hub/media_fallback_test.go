package hub

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestMediaReaderUsesExactEnabledDeclaredRoute(t *testing.T) {
	m := ConnectionModel{ID: "same-model", Enabled: true, ImageCapable: true, AudioCapable: true, VideoCapable: true}
	c := ModelConnection{ID: "one", Revision: 7, Name: "One", Enabled: true, Protocol: "openai_chat", Endpoint: "http://localhost:4000/v1/chat/completions", Models: []ConnectionModel{m}}
	r := c.Reader(m)
	other := c
	other.ID = "other"
	entries := []ModelConnection{other, c}
	f := MediaFallback{Image: r, Audio: r, Video: r}
	if f.Validate() != nil {
		t.Fatal("valid selection rejected")
	}
	if got, _, err := r.ResolveFile(entries, "audio/wav"); err != nil || got.AccountSource != "connection:one" {
		t.Fatal("wrong account", got, err)
	}
	for _, bad := range []string{"audio/flac", "video/mp4", "application/pdf"} {
		if _, _, err := r.ResolveFile(entries, bad); err == nil {
			t.Fatal("wrong format accepted", bad)
		}
	}
	primary := MediaInputsFor(c.Target(m), entries, false)
	for _, tc := range []struct {
		support MediaInputs
		mime    string
		reader  MediaReader
		send    bool
	}{
		{primary, "image/jpeg", MediaReader{}, false},
		{primary, "audio/wav", MediaReader{}, true},
		{primary, "audio/flac", r, true},
		{primary, "video/mp4", r, true},
		{MediaInputs{}, "audio/wav", r, true},
		{MediaInputs{}, "application/pdf", MediaReader{}, false},
	} {
		if reader, send := f.Delivery(tc.support, tc.mime); reader != tc.reader || send != tc.send {
			t.Errorf("%s: got %v %t", tc.mime, reader, send)
		}
	}
	if _, send := (MediaFallback{}).Delivery(MediaInputs{}, "image/jpeg"); send {
		t.Fatal("disabled reader did work")
	}
	for _, change := range []func(*ModelConnection){
		func(c *ModelConnection) { c.Revision++ }, func(c *ModelConnection) { c.Enabled = false },
		func(c *ModelConnection) { c.Models[0].Enabled = false }, func(c *ModelConnection) { c.Models[0].ImageCapable = false },
		func(c *ModelConnection) { c.Models[0].ID = "other-model" }, func(c *ModelConnection) { c.ID = "other" },
	} {
		changed := c
		changed.Models = []ConnectionModel{m}
		change(&changed)
		if _, _, err := r.Resolve([]ModelConnection{other, changed}, MediaImage); err == nil {
			t.Fatal("accepted disabled, changed or deleted route")
		}
	}
	m.Protocol = "anthropic"
	c.Models = []ConnectionModel{m}
	if _, _, err := r.ResolveFile([]ModelConnection{c}, "image/tiff"); err == nil {
		t.Fatal("accepted unsupported original")
	}
	if _, _, err := r.ResolveFile([]ModelConnection{c}, "image/webp"); err != nil {
		t.Fatal(err)
	}
	m.Protocol = "gemini"
	c.Models = []ConnectionModel{m}
	if _, _, err := r.ResolveFile([]ModelConnection{c}, "video/mp4"); err != nil {
		t.Fatal("ignored per-model protocol", err)
	}
	for _, value := range []MediaReader{{ConnectionID: "c", ModelID: "m"}, {Revision: 1, ModelID: "m"}, {Revision: 1, ConnectionID: "c"}, {Revision: 1, ConnectionID: "c", ModelID: "invalid\nname"}} {
		if (MediaFallback{Image: value}).Validate() == nil {
			t.Fatal("incomplete reader identity accepted")
		}
	}
	// Empty choices must not change older serialized recipe digests.
	for _, value := range []any{Capabilities{}, Settings{}} {
		raw, err := json.Marshal(value)
		if err != nil || bytes.Contains(raw, []byte("media_fallback")) {
			t.Fatal("zero choice changed old recipe", err)
		}
	}
}

func TestMediaReaderBatchBoundaries(t *testing.T) {
	var budget MediaInputBudget
	if budget.Include(0) == nil || budget.Include(-1) == nil || budget.Include(MaxMediaInputBytes+1) == nil {
		t.Fatal("invalid size")
	}
	for range 4 {
		if err := budget.Include(1); err != nil {
			t.Fatal(err)
		}
	}
	if budget.Include(1) == nil {
		t.Fatal("too many files")
	}
	budget = MediaInputBudget{}
	if budget.Include(MaxMediaInputBytes) != nil || budget.Include(1) == nil {
		t.Fatal("aggregate byte limit")
	}
}

func TestMediaPreviewUsesStableConnectionIdentity(t *testing.T) {
	m := ConnectionModel{ID: "image", Enabled: true, ImageCapable: true}
	c := ModelConnection{ID: "work", Enabled: true, Revision: 4, Protocol: "openai_chat", Models: []ConnectionModel{m}}
	target := c.Target(m)
	target.AccountSource += "@1"
	if !MediaInputsFor(target, []ModelConnection{c}, false).Accepts("image/png") {
		t.Fatal("historical revision suffix hid the primary image capability")
	}
	target.EngineID = "codex"
	if MediaInputsFor(target, []ModelConnection{c}, false).Accepts("image/png") {
		t.Fatal("CLI claimed a native image route")
	}
}

func TestMediaDeliveryBindsOriginalToOneDestination(t *testing.T) {
	target := Target{EngineID: "alva", AccountSource: "connection:one", ModelID: "primary"}
	other := target
	other.AccountSource = "connection:two"
	reader := MediaReader{ConnectionID: "first", ModelID: "reader", Revision: 4}
	second := reader
	second.ConnectionID = "second"
	changed := reader
	changed.Revision++
	seen := map[string]bool{}
	for _, key := range []string{
		MediaDeliveryFingerprint(target, MediaReader{}, false),
		MediaDeliveryFingerprint(target, MediaReader{}, true),
		MediaDeliveryFingerprint(other, MediaReader{}, true),
		MediaDeliveryFingerprint(target, reader, true),
		MediaDeliveryFingerprint(target, second, true),
		MediaDeliveryFingerprint(target, changed, true),
	} {
		if len(key) != 64 || seen[key] {
			t.Fatal("delivery decisions must remain distinct")
		}
		seen[key] = true
	}
}
