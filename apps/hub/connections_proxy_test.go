package hub

import "testing"

func TestValidateConnectionProxyURLAndApply(t *testing.T) {
	for _, good := range []string{
		"",
		"http://127.0.0.1:7890",
		"https://proxy.internal:8443/",
		"socks5://127.0.0.1:7891",
		"socks5h://127.0.0.1:7891",
	} {
		if _, err := ValidateConnectionProxyURL(good); err != nil {
			t.Fatalf("ValidateConnectionProxyURL(%q) unexpected error: %v", good, err)
		}
	}
	for _, bad := range []string{
		"http://user:secret@127.0.0.1:7890",
		"ftp://127.0.0.1:21",
		"http://127.0.0.1:7890/sub",
		"http://127.0.0.1:7890?x=1",
		"http://127.0.0.1:7890#frag",
		"127.0.0.1:7890",
	} {
		if _, err := ValidateConnectionProxyURL(bad); err == nil {
			t.Fatalf("ValidateConnectionProxyURL(%q) should fail", bad)
		}
	}

	base := ModelConnection{ID: "conn-1"}
	got, _, err := base.Apply(ConnectionUpdate{
		ID:       "conn-1",
		Name:     "Proxied",
		Protocol: "openai_chat",
		Endpoint: "https://api.example.com/v1/chat/completions",
		ProxyURL: "  http://127.0.0.1:7890  ",
		Auth:     "none",
		Enabled:  true,
		Models:   []ConnectionModel{{ID: "m1", Enabled: true}},
	}, ConnectionSecrets{})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got.ProxyURL != "http://127.0.0.1:7890" {
		t.Fatalf("got ProxyURL %q", got.ProxyURL)
	}
	other := got.Clone()
	other.ProxyURL = ""
	if got.SameConfiguration(other) {
		t.Fatal("SameConfiguration should detect ProxyURL change")
	}
}
