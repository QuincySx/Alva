package hub

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

type ShellSandboxSettings struct {
	Enabled      bool `json:"enabled,omitempty"`
	AllowNetwork bool `json:"allow_network,omitempty"`
}

type ShellSettings struct {
	Executable         string            `json:"executable"`
	Env                map[string]string `json:"env,omitempty"`
	Enabled            bool              `json:"enabled"`
	HostAccessApproved bool              `json:"host_access_approved"`
	// Disabled records an explicit user opt-out of the built-in OS shell when
	// no custom executable or environment is configured.
	Disabled bool                 `json:"disabled,omitempty"`
	Sandbox  ShellSandboxSettings `json:"sandbox,omitzero"`
}

// Custom reports whether the shell overrides the built-in OS executable or
// injects custom environment variables (which requires per-workspace approval).
func (s ShellSettings) Custom() bool {
	return s.Executable != "" || len(s.Env) > 0
}

// DefaultShellExecutable returns the absolute path of the platform's built-in
// shell used when Shell is enabled without a custom executable.
func DefaultShellExecutable() string {
	if runtime.GOOS == "windows" {
		if comspec := os.Getenv("COMSPEC"); filepath.IsAbs(comspec) {
			return comspec
		}
		if root := os.Getenv("SystemRoot"); filepath.IsAbs(root) {
			return filepath.Join(root, "System32", "cmd.exe")
		}
		return `C:\Windows\System32\cmd.exe`
	}
	return "/bin/sh"
}
type WebSettings struct {
	Enabled               bool     `json:"enabled"`
	NetworkAccessApproved bool     `json:"network_access_approved"`
	ReadURLs              bool     `json:"read_urls"`
	SearchEndpoint        string   `json:"search_endpoint,omitempty"`
	AllowedPrivateOrigins []string `json:"allowed_private_origins,omitempty"`
	TimeoutMS             int      `json:"timeout_ms,omitempty"`
}
type ToolSettings struct {
	Planning    bool          `json:"planning"`
	Notebook    bool          `json:"notebook"`
	Interaction bool          `json:"interaction"`
	Utility     bool          `json:"utility"`
	Shell       ShellSettings `json:"shell"`
	Web         WebSettings   `json:"web"`
}
type ToolSettingsStore interface {
	ReplaceTools(context.Context, string, ToolSettings) error
	SetToolEnabled(context.Context, string, string, bool, bool) error
}

func (s ToolSettings) Validate() error {
	if s.Shell.Custom() {
		// Reuse only the pure argv/env bounds; a custom shell still has separate
		// full-host consent and never inherits Hook approval.
		n, err := (NativeCommand{Command: s.Shell.Executable, Env: s.Shell.Env, Enabled: s.Shell.Enabled, HostAccessApproved: s.Shell.HostAccessApproved}).validate(0)
		if err != nil {
			return err
		}
		if n > 64<<10 {
			return errors.New("shell configuration exceeds 64 KiB")
		}
		if !filepath.IsAbs(s.Shell.Executable) {
			return errors.New("absolute explicit shell executable required")
		}
	} else if s.Shell.HostAccessApproved && !s.Shell.Enabled {
		return errors.New("shell host approval requires enablement")
	} else if s.Shell.Disabled && (s.Shell.Enabled || s.Shell.HostAccessApproved) {
		return errors.New("disabled default shell cannot be enabled or approved")
	}
	if !s.Shell.Sandbox.Enabled && s.Shell.Sandbox.AllowNetwork {
		return errors.New("shell sandbox network access requires sandbox enablement")
	}
	w := s.Web
	if w.Enabled && (!w.NetworkAccessApproved || !w.ReadURLs && w.SearchEndpoint == "") {
		return errors.New("web capability requires independent network consent and a configured operation")
	}
	if w.TimeoutMS < 0 || w.TimeoutMS > 60000 || len(w.AllowedPrivateOrigins) > 16 {
		return errors.New("web timeout/origin budget exceeded")
	}
	checkURL := func(raw string) (*url.URL, error) {
		u, err := url.Parse(raw)
		if err != nil || len(raw) > 4096 || !utf8.ValidString(raw) || strings.ContainsAny(raw, "\x00\r\n") || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Scheme != "http" && u.Scheme != "https" {
			return nil, errors.New("explicit bounded HTTP(S) URL without credentials/query/fragment required")
		}
		return u, nil
	}
	if w.SearchEndpoint != "" {
		if _, err := checkURL(w.SearchEndpoint); err != nil {
			return err
		}
	}
	for _, raw := range w.AllowedPrivateOrigins {
		u, err := checkURL(raw)
		if err != nil {
			return err
		}
		if u.Path != "" || u.Scheme+"://"+u.Host != raw {
			return errors.New("private web grants must be exact origins")
		}
	}
	return nil
}
