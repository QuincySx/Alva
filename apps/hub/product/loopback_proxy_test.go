package product

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLoopbackModelProxyAuthStripsTokenAndRevokes(t *testing.T) {
	var seenAuth string
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	proxy, err := StartLoopbackModelProxy("sess-42", upstream)
	if err != nil {
		t.Fatalf("StartLoopbackModelProxy: %v", err)
	}
	defer proxy.Revoke()

	// Unauthorized request rejected.
	resp, err := http.Get(proxy.BaseURL + "/v1/responses")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	// Authorized request succeeds and strips proxy token before upstream.
	req, _ := http.NewRequest(http.MethodPost, proxy.BaseURL+"/v1/responses", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+proxy.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("expected 200 ok, got %d %q", resp.StatusCode, string(body))
	}
	if seenAuth != "" {
		t.Fatalf("expected proxy token stripped before upstream, got %q", seenAuth)
	}

	// Revoke closes listener cleanly.
	if err := proxy.Revoke(); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
}
