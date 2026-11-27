// INPUT: Concrete DTO and arbitrary protocol JSON byte fixtures
// OUTPUT: Duplicate/key-case/Unicode/depth/null denial, unknown-protocol-field preservation and single-pass DecodeObject regressions
// POS: [platform / host primitive] Shared input ambiguity acceptance without HTTP, credentials, model calls or product state
package strictjson

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSharedValidation(t *testing.T) {
	type dto struct {
		Token string `json:"token"`
	}
	for _, data := range []string{`null`, `[]`, `{"Token":"x"}`, `{"token":"a","token":"b"}`, `{"token":"\ud800"}`, `{"unknown":"x"}`} {
		if err := ValidateObject([]byte(data), &dto{}); err == nil {
			t.Fatal("ambiguous DTO accepted", data)
		}
	}
	if err := ValidateObject([]byte(`{"token":"valid"}`), &dto{}); err != nil {
		t.Fatal(err)
	}
	if err := Validate([]byte(`{"unknown_future_field":{"value":1}}`)); err != nil {
		t.Fatal("generic protocol discarded future field", err)
	}
	for _, data := range []string{`null`, `[]`, `{"x":{"a":1,"a":2}}`, `{"x":` + strings.Repeat("[", 70) + `0` + strings.Repeat("]", 70) + `}`} {
		if err := Validate([]byte(data)); err == nil {
			t.Fatal("invalid/ambiguous document", data)
		}
	}
}

func TestDecodeObjectSinglePass(t *testing.T) {
	type nested struct {
		Label string `json:"label"`
	}
	type dto struct {
		Action   string            `json:"action"`
		Query    string            `json:"query,omitempty"`
		Count    *int              `json:"count"`
		Flag     bool              `json:"flag"`
		Ratio    float64           `json:"ratio"`
		Items    []nested          `json:"items"`
		Labels   map[string]string `json:"labels"`
		Metadata json.RawMessage   `json:"metadata"`
		At       time.Time         `json:"at"`
		Omitted  string            `json:"-"`
	}

	raw := []byte(`{"action":"run","query":"hello\nworld","count":0,"flag":true,"ratio":1.25,"items":[{"label":"one"}],"labels":{"k":"v"},"metadata":{"nested":true},"at":"2026-11-27T01:00:00Z"}`)
	got, err := DecodeObject[dto](raw, DecodeOptions{
		MaxBytes:   4096,
		Allowed:    map[string]bool{"action": true, "query": true, "count": true, "flag": true, "ratio": true, "items": true, "labels": true, "metadata": true, "at": true},
		Required:   []string{"action", "count"},
		RejectNull: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Action != "run" || got.Query != "hello\nworld" || got.Count == nil || *got.Count != 0 || !got.Flag || got.Ratio != 1.25 {
		t.Fatalf("unexpected decoded scalar values: %+v", got)
	}
	if len(got.Items) != 1 || got.Items[0].Label != "one" || got.Labels["k"] != "v" || string(got.Metadata) != `{"nested":true}` || got.At.IsZero() {
		t.Fatalf("unexpected decoded composite values: %+v", got)
	}

	opts := DecodeOptions{
		MaxBytes:   256,
		Allowed:    map[string]bool{"action": true, "count": true, "metadata": true, "items": true},
		Required:   []string{"action"},
		RejectNull: true,
	}
	for _, invalid := range []string{
		`null`,
		`[]`,
		`{"action":"run"} {"action":"run"}`,
		`{"Action":"run"}`,
		`{"action":"run","action":"stop"}`,
		`{"action":"run","query":"disallowed"}`,
		`{"action":"run","unknown":"x"}`,
		`{"action":null}`,
		`{"action":"run","metadata":null}`,
		`{"count":0}`,
		`{"action":"run","metadata":{"dup":1,"dup":2}}`,
		`{"action":"run","metadata":` + strings.Repeat("[", 70) + `0` + strings.Repeat("]", 70) + `}`,
		`{"action":"\ud800"}`,
		`{"action":123}`,
		`{"action":"run","count":"bad"}`,
		`{"action":"run","items":"bad"}`,
		`{"action":"` + strings.Repeat("a", 300) + `"}`,
	} {
		if _, err := DecodeObject[dto]([]byte(invalid), opts); err == nil {
			t.Fatalf("expected error for %s", invalid)
		}
	}
}

type strictEmbedded struct {
	Inner string `json:"inner"`
}

type strictEmbeddedDTO struct {
	strictEmbedded
	Outer string `json:"outer"`
}

type strictStringDTO struct {
	Count int `json:"count,string"`
}

type strictDashDTO struct {
	Dash string `json:"-,"`
}

type strictIgnoredDTO struct {
	Hidden string `json:"-"`
	Value  any    `json:"value"`
}

func TestUnsupportedFieldFormsFailClosed(t *testing.T) {
	assertRejected := func(name string, decode func() error, validate func() error) {
		t.Helper()
		if decode() == nil {
			t.Fatal("DecodeObject accepted", name)
		}
		if validate() == nil {
			t.Fatal("ValidateObject accepted", name)
		}
	}
	assertRejected("embedded", func() error {
		_, err := DecodeObject[strictEmbeddedDTO]([]byte(`{"inner":"a","outer":"b"}`), DecodeOptions{})
		return err
	}, func() error { return ValidateObject([]byte(`{"inner":"a","outer":"b"}`), &strictEmbeddedDTO{}) })
	assertRejected(",string", func() error {
		_, err := DecodeObject[strictStringDTO]([]byte(`{"count":"1"}`), DecodeOptions{})
		return err
	}, func() error { return ValidateObject([]byte(`{"count":"1"}`), &strictStringDTO{}) })
	assertRejected("-,", func() error {
		_, err := DecodeObject[strictDashDTO]([]byte(`{"-":"x"}`), DecodeOptions{})
		return err
	}, func() error { return ValidateObject([]byte(`{"-":"x"}`), &strictDashDTO{}) })

	value, err := DecodeObject[strictIgnoredDTO]([]byte(`{"value":{"nested":[1,true]}}`), DecodeOptions{})
	if err != nil || value.Hidden != "" || value.Value == nil {
		t.Fatal("ignored field or interface value not decoded", value, err)
	}
	if _, err = DecodeObject[strictIgnoredDTO]([]byte(`{"Hidden":"x"}`), DecodeOptions{}); err == nil {
		t.Fatal("ignored field accepted as key")
	}
}
