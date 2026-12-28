package herdr

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestInputAndSSHScope(t *testing.T) {
	c := &Client{run: func(context.Context, func(io.Reader, io.Writer) error) error {
		t.Fatal("unexpected execution")
		return nil
	}}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	target := listedCore(t)
	if c.Control(t.Context(), target, nil, nil) == nil || !errors.Is(c.Control(cancelled, target, make(chan []byte), nil), context.Canceled) {
		t.Fatal("accepted an absent or revoked input stream")
	}
	for _, host := range []string{"-O", "-V", "user@", "a@@b", " user", "host\n", "host -p 42", "abc;echo", "user@-flag", "user@abc:22", strings.Repeat("a", 321)} {
		if _, err := New(host); err == nil {
			t.Errorf("accepted host %q", host)
		}
		if _, err := sshArgs(host); err == nil {
			t.Errorf("accepted SSH argument %q", host)
		}
	}
	for _, host := range []string{"local-01", "dev@studio", "dev@::1", "10.0.0.2"} {
		args, err := sshArgs(host)
		if err != nil || len(args) < 4 || !slices.Equal(args[len(args)-4:], []string{"--", host, "hc", "connect"}) {
			t.Fatal(host, args, err)
		}
		for _, flag := range []string{"-oStrictHostKeyChecking=yes", "-oBatchMode=yes", "-oUpdateHostKeys=no", "-oClearAllForwardings=yes", "-oPermitLocalCommand=no", "-a", "-x", "-T"} {
			if !slices.Contains(args, flag) {
				t.Errorf("missing SSH protection %q", flag)
			}
		}
	}
}

func TestCoreUntrustedMetadata(t *testing.T) {
	list := func(record string) ([]Terminal, error) {
		wire := coreHello(false) + coreLine(3, `{"terminals":[`+record+`]}`)
		c := &Client{run: coreRunner(wire, new(bytes.Buffer))}
		return c.List(t.Context())
	}
	record := strings.Replace(coreRecord, "检查更新", `检查\u001b更新\u202e`, 1)
	items, err := list(strings.Replace(record, "working", `working\u0007`, 1))
	if err != nil || len(items) != 1 || items[0].Title != "检查更新" || items[0].Status != "working" || items[0].Identity == "" {
		t.Fatal(items, err)
	}
	for _, id := range []string{`t1\u001b`, `t\u202e1`, strings.Repeat("a", 257)} {
		if _, err := list(strings.Replace(coreRecord, "t1", id, 1)); err == nil {
			t.Errorf("accepted ambiguous terminal ID %q", id)
		}
	}
}
