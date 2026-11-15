// INPUT: Ordered key edits applied to a saved connection with synthetic keys.
// OUTPUT: Regressions for reorder/remove/add/keep, bounds, exclusive edit modes, redacted hints and legacy single-key edits.
// POS: [L7 Hub product tests] Pure connection policy; no network or storage
package hub

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func keyedBase(t *testing.T, keys ...string) (ModelConnection, ConnectionSecrets) {
	t.Helper()
	base := ModelConnection{ID: "conn-1"}
	update := ConnectionUpdate{ID: "conn-1", Name: "Fixture", Protocol: "openai_chat", Endpoint: "https://api.example.com/v1/chat/completions", Auth: "api_key", Enabled: true,
		ReplaceKeys: true}
	for _, key := range keys {
		update.Keys = append(update.Keys, ConnectionKeyEdit{Keep: -1, Value: key})
	}
	saved, secret, err := base.Apply(update, ConnectionSecrets{})
	if err != nil {
		t.Fatal(err)
	}
	return saved, secret
}

func edit(c ModelConnection, keys ...ConnectionKeyEdit) ConnectionUpdate {
	return ConnectionUpdate{ID: c.ID, ExpectedRevision: c.Revision, Name: c.Name, Protocol: c.Protocol, Endpoint: c.Endpoint, Auth: c.Auth, Enabled: c.Enabled, ReplaceKeys: true, Keys: keys}
}

func TestApplyReorderRemoveAddAndKeepKeys(t *testing.T) {
	saved, secret := keyedBase(t, "sk-aaaaaaaaaaaa-0001", "sk-bbbbbbbbbbbb-0002", "sk-cccccccccccc-0003")
	if got := secret.Keys(); len(got) != 3 || secret.APIKey != got[0] || !saved.HasAPIKey || len(saved.KeyHints) != 3 {
		t.Fatalf("initial keys %v hints %v", got, saved.KeyHints)
	}
	// reorder: c, a ; remove b ; add new d at the end
	next, nextSecret, err := saved.Apply(edit(saved, ConnectionKeyEdit{Keep: 2}, ConnectionKeyEdit{Keep: 0}, ConnectionKeyEdit{Keep: -1, Value: "sk-dddddddddddd-0004"}), secret)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sk-cccccccccccc-0003", "sk-aaaaaaaaaaaa-0001", "sk-dddddddddddd-0004"}
	if got := nextSecret.APIKeys; fmt.Sprint(got) != fmt.Sprint(want) || nextSecret.APIKey != want[0] {
		t.Fatalf("keys %v", got)
	}
	if fmt.Sprint(next.KeyHints) != "[0003 0001 0004]" || next.Revision != saved.Revision+1 {
		t.Fatalf("hints %v", next.KeyHints)
	}
	// removing all keys through an empty list behaves like clearing: keyless connection.
	cleared, clearedSecret, err := next.Apply(edit(next), nextSecret)
	if err != nil || cleared.HasAPIKey || cleared.Auth != "none" || len(clearedSecret.Keys()) != 0 || len(cleared.KeyHints) != 0 {
		t.Fatalf("empty list: %+v %v", cleared, err)
	}
}

func TestApplyRejectsBadKeyEdits(t *testing.T) {
	saved, secret := keyedBase(t, "sk-aaaaaaaaaaaa-0001", "sk-bbbbbbbbbbbb-0002")
	cases := map[string][]ConnectionKeyEdit{
		"keep past the end":  {{Keep: 2}},
		"empty new value":    {{Keep: -1, Value: ""}},
		"newline in value":   {{Keep: -1, Value: "a\nb"}},
		"nine keys":          nil,
		"overlong key value": {{Keep: -1, Value: strings.Repeat("k", 8193)}},
	}
	for i := 0; i < MaxConnectionKeys+1; i++ {
		cases["nine keys"] = append(cases["nine keys"], ConnectionKeyEdit{Keep: -1, Value: fmt.Sprintf("sk-key-%012d", i)})
	}
	for name, keys := range cases {
		if _, _, err := saved.Apply(edit(saved, keys...), secret); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	eight := make([]ConnectionKeyEdit, MaxConnectionKeys)
	for i := range eight {
		eight[i] = ConnectionKeyEdit{Keep: -1, Value: fmt.Sprintf("sk-key-%012d", i)}
	}
	if _, _, err := saved.Apply(edit(saved, eight...), secret); err != nil {
		t.Fatalf("exactly eight keys rejected: %v", err)
	}
	// ReplaceKeys is exclusive with the single-key edits.
	mixed := edit(saved, ConnectionKeyEdit{Keep: 0})
	mixed.APIKey = "sk-other-123456789"
	if _, _, err := saved.Apply(mixed, secret); err == nil {
		t.Error("ReplaceKeys with APIKey accepted")
	}
	mixed.APIKey, mixed.ClearAPIKey = "", true
	if _, _, err := saved.Apply(mixed, secret); err == nil {
		t.Error("ReplaceKeys with ClearAPIKey accepted")
	}
}

func TestKeyHintsNeverExposeMoreThanFourCharacters(t *testing.T) {
	secretKey := "sk-live-abcdefghijklmnop-WXYZ"
	saved, _ := keyedBase(t, secretKey, "short-key", "exactly12chr")
	if saved.KeyHints[0] != "WXYZ" || saved.KeyHints[1] != "" || saved.KeyHints[2] != "2chr" {
		t.Fatalf("hints %q", saved.KeyHints)
	}
	for i, hint := range saved.KeyHints {
		if len([]rune(hint)) > 4 {
			t.Fatalf("hint %d too long: %q", i, hint)
		}
	}
	data, _ := json.Marshal(saved)
	if strings.Contains(string(data), "abcdefghijklmnop") || strings.Contains(string(data), "short-key") {
		t.Fatalf("serialized connection exposes key material: %s", data)
	}
	if got := KeyHint("élève-clé-très-secrète-ÀÉÎÕ"); got != "ÀÉÎÕ" {
		t.Fatalf("multi-byte hint %q", got)
	}
	if text := fmt.Sprintf("%v %#v", ConnectionKeyEdit{Keep: -1, Value: secretKey}, ConnectionKeyEdit{Value: secretKey}); strings.Contains(text, secretKey) {
		t.Fatal("key edit printed its value")
	}
}

func TestLegacySingleKeyEditsStillWork(t *testing.T) {
	// A secret carrying only the older APIKey is one key.
	base := ModelConnection{ID: "conn-1"}
	update := ConnectionUpdate{ID: "conn-1", Name: "Legacy", Protocol: "openai_chat", Endpoint: "https://api.example.com/v1/chat/completions", Auth: "api_key", Enabled: true, APIKey: "sk-first-aaaaaaaaaa-1111"}
	saved, secret, err := base.Apply(update, ConnectionSecrets{})
	if err != nil || len(secret.APIKeys) != 1 || saved.KeyHints[0] != "1111" {
		t.Fatalf("%+v %v", saved, err)
	}
	// APIKey replaces only the first of several keys.
	multi, multiSecret := keyedBase(t, "sk-aaaaaaaaaaaa-0001", "sk-bbbbbbbbbbbb-0002")
	replace := edit(multi)
	replace.ReplaceKeys, replace.APIKey = false, "sk-new-first-aaaa-9999"
	replaced, replacedSecret, err := multi.Apply(replace, multiSecret)
	if err != nil || fmt.Sprint(replacedSecret.APIKeys) != "[sk-new-first-aaaa-9999 sk-bbbbbbbbbbbb-0002]" || fmt.Sprint(replaced.KeyHints) != "[9999 0002]" {
		t.Fatalf("%v %+v", replacedSecret.APIKeys, err)
	}
	// A blank edit preserves every key; a legacy single APIKey secret is read as one key.
	keep := edit(multi)
	keep.ReplaceKeys = false
	kept, keptSecret, err := multi.Apply(keep, ConnectionSecrets{APIKey: "sk-only-legacy-0000"})
	if err != nil || len(keptSecret.APIKeys) != 1 || kept.KeyHints[0] != "0000" {
		t.Fatalf("legacy secret: %+v %v", keptSecret.APIKeys, err)
	}
	// ClearAPIKey removes all of them.
	clear := edit(multi)
	clear.ReplaceKeys, clear.ClearAPIKey = false, true
	cleared, clearedSecret, err := multi.Apply(clear, multiSecret)
	if err != nil || cleared.HasAPIKey || len(clearedSecret.Keys()) != 0 || clearedSecret.APIKey != "" {
		t.Fatalf("clear: %+v %v", cleared, err)
	}
	// Auth none drops every key.
	none := edit(multi)
	none.ReplaceKeys, none.Auth = false, "none"
	dropped, droppedSecret, err := multi.Apply(none, multiSecret)
	if err != nil || dropped.HasAPIKey || len(droppedSecret.Keys()) != 0 {
		t.Fatalf("none: %+v %v", dropped, err)
	}
}
