package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/cmd/internal/cliutil"
	"github.com/QuincySx/Alva/platform/system/terminaltext"
)

type remoteClientOptions struct {
	serverURL string
	tokenFile string
	tokenFD   int
	list      bool
	history   bool
	after     uint64
	session   string
	workspace string
	title     string
	prompt    string
	timeout   time.Duration
}

func validateServerURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid --server URL; expected http://127.0.0.1:<port> or https://<host>")
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			return u, nil
		}
		if ip, ipErr := netip.ParseAddr(host); ipErr == nil && ip.IsLoopback() {
			return u, nil
		}
		return nil, errors.New("plain http:// --server is only permitted for loopback addresses")
	default:
		return nil, errors.New("unsupported --server scheme; use http:// (loopback) or https://")
	}
}

func runRemoteClient(ctx context.Context, opts remoteClientOptions, output io.Writer) error {
	base, err := validateServerURL(opts.serverURL)
	if err != nil {
		return err
	}
	tokenSource := cliutil.APIKeySource{FD: opts.tokenFD, File: opts.tokenFile}
	if err := tokenSource.Validate(); err != nil {
		return err
	}
	rawToken, err := tokenSource.Read(ctx, nil, 4096)
	if err != nil {
		return fmt.Errorf("read server token: %w", err)
	}
	token := strings.TrimSpace(rawToken)
	if token == "" {
		return errors.New("--server requires explicit --token-file or --token-fd")
	}
	modeCount := 0
	if opts.list {
		modeCount++
	}
	if opts.history {
		modeCount++
	}
	if strings.TrimSpace(opts.prompt) != "" {
		modeCount++
	}
	if modeCount != 1 {
		return errors.New("--server requires exactly one of --sessions, --history, or --prompt")
	}
	if opts.history && opts.session == "" {
		return errors.New("--history requires --session")
	}

	reqCtx, cancel := context.WithTimeout(ctx, opts.timeout)
	defer cancel()
	hc := &http.Client{Timeout: opts.timeout}
	defer hc.CloseIdleConnections()
	root := strings.TrimRight(base.String(), "/")

	doJSON := func(c context.Context, method, path string, body any, out any) (int, error) {
		var r io.Reader
		if body != nil {
			b, mErr := json.Marshal(body)
			if mErr != nil {
				return 0, mErr
			}
			r = bytes.NewReader(b)
		}
		req, rErr := http.NewRequestWithContext(c, method, root+path, r)
		if rErr != nil {
			return 0, rErr
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json; charset=utf-8")
		}
		resp, dErr := hc.Do(req)
		if dErr != nil {
			return 0, dErr
		}
		defer resp.Body.Close()
		data, rErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if rErr != nil {
			return resp.StatusCode, rErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return resp.StatusCode, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, terminaltext.Escape(strings.TrimSpace(string(data))))
		}
		if out != nil && len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, out); err != nil {
				return resp.StatusCode, err
			}
		}
		return resp.StatusCode, nil
	}

	switch {
	case opts.list:
		var page struct {
			Sessions []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"sessions"`
		}
		if _, err := doJSON(reqCtx, http.MethodGet, "/v1/sessions?limit=64", nil, &page); err != nil {
			return err
		}
		for _, s := range page.Sessions {
			fmt.Fprintf(output, "%s\t%s\n", s.ID, terminaltext.Escape(s.Title))
		}
		return nil

	case opts.history:
		path := "/v1/sessions/" + url.PathEscape(opts.session) + "/history?limit=64"
		if opts.after > 0 {
			path += "&after=" + strconv.FormatUint(opts.after, 10)
		}
		var entries []json.RawMessage
		if _, err := doJSON(reqCtx, http.MethodGet, path, nil, &entries); err != nil {
			return err
		}
		for _, entry := range entries {
			fmt.Fprintln(output, string(entry))
		}
		return nil

	default:
		sessionID := strings.TrimSpace(opts.session)
		if sessionID == "" {
			var created struct {
				ID string `json:"id"`
			}
			payload := map[string]any{
				"title":     opts.title,
				"prompt":    opts.prompt,
				"workspace": opts.workspace,
			}
			if _, err := doJSON(reqCtx, http.MethodPost, "/v1/sessions", payload, &created); err != nil {
				return err
			}
			sessionID = created.ID
		}
		var admitted struct {
			TurnID      string `json:"turn_id"`
			ExecutionID string `json:"execution_id"`
			Status      string `json:"status"`
		}
		turnPath := "/v1/sessions/" + url.PathEscape(sessionID) + "/turns"
		if _, err := doJSON(reqCtx, http.MethodPost, turnPath, map[string]any{"prompt": opts.prompt}, &admitted); err != nil {
			return err
		}
		fmt.Fprintf(output, "session=%s\tturn=%s\texecution=%s\tstatus=%s\n", sessionID, admitted.TurnID, admitted.ExecutionID, admitted.Status)
		return nil
	}
}
