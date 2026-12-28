package desktopapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
)

func TestDesktopCodec(t *testing.T) {
	zero := false
	type sample struct {
		Update  hub.PreferenceUpdate
		Strings []string
		Data    map[string][]byte
		Picture image.Image
	}
	want := sample{hub.PreferenceUpdate{ExpectedRevision: 1 << 60, KeepTerminals: &zero}, []string{}, map[string][]byte{"x": {1, 2, 3}}, image.NewNRGBA(image.Rect(0, 0, 2, 3))}
	q := packet(nil)
	q.field(&want)
	var b bytes.Buffer
	if e := q.send(&b); e != nil {
		t.Fatal(e)
	}
	r, e := receive(&b)
	if e != nil {
		t.Fatal(e)
	}
	var got sample
	r.field(&got)
	if e := r.done(); e != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(e, got)
	}
	for i := 0; i < 8; i++ {
		d := packet(make([]byte, i))
		var v sample
		d.field(&v)
		if d.done() == nil {
			t.Fatal("truncated request")
		}
	}
}

// Interface parameters must have an explicit encoding; channels and
// implementation objects must never enter the application protocol.
func TestDesktopContract(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var check func(reflect.Type)
	check = func(typ reflect.Type) {
		if typ == reflect.TypeFor[product.TurnStart]() || typ == reflect.TypeFor[map[string]any]() || seen[typ] || typ == clockType || typ == contextType || typ == pictureType || typ == reflect.TypeFor[error]() {
			return
		}
		seen[typ] = true
		switch typ.Kind() {
		case reflect.Map:
			check(typ.Key())
			check(typ.Elem())
		case reflect.Array, reflect.Pointer, reflect.Slice:
			check(typ.Elem())
		case reflect.Struct:
			count := 0
			for i := 0; i < typ.NumField(); i++ {
				f := typ.Field(i)
				if f.IsExported() {

					check(f.Type)
				} else {
					count++
				}
			}
			if count != 0 {
				fields := product.DesktopFields(reflect.New(typ).Interface())
				if len(fields) != count {
					t.Errorf("%s has %d unaccounted private fields", typ, count-len(fields))
				}
				for _, v := range fields {
					check(reflect.TypeOf(v).Elem())
				}
			}
		case reflect.Func:
			for i := 0; i < typ.NumIn(); i++ {
				check(typ.In(i))
			}
			for i := 0; i < typ.NumOut(); i++ {
				check(typ.Out(i))
			}
		case reflect.Interface, reflect.Chan, reflect.UnsafePointer, reflect.Uintptr:
			t.Errorf("unsupported %s", typ)
		}
	}
	ct := reflect.TypeFor[Client]()
	for i := 0; i < ct.NumField(); i++ {
		port := ct.Field(i).Type
		if port.Kind() != reflect.Interface {
			check(port)
			continue
		}
		for j := 0; j < port.NumMethod(); j++ {
			check(port.Method(j).Type)
		}
	}
}

type fileFixture struct {
	Operations
	stopped chan struct{}
}

func (f *fileFixture) WatchWorkspaceFile(ctx context.Context, id, branch, path string, notify func()) error {
	defer close(f.stopped)
	notify()
	<-ctx.Done()
	return ctx.Err()
}
func (f *fileFixture) ListWorkspaceDirectoryProgress(ctx context.Context, id, branch, path string, n int, notify func(product.WorkspaceDirectoryListing)) (product.WorkspaceDirectoryListing, error) {
	v := product.WorkspaceDirectoryListing{Path: path, Revision: "rev"}
	notify(v)
	return v, nil
}
func TestDesktopCallbacksAndCancellation(t *testing.T) {
	root, e := os.MkdirTemp("/tmp", "alva-ipc-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(root)
	path := filepath.Join(root, "test.sock")
	ln, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f := &fileFixture{stopped: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{Client: &Client{Operations: f}, Close: func(context.Context) error { return nil }}, nil
		})
	}()
	l, e := Connect(ctx, path, nil, func(e error) { t.Error(e) })
	if e != nil {
		t.Fatal(e)
	}
	var seen string
	v, e := l.Client.ListWorkspaceDirectoryProgress(ctx, "s", "b", ".", 1, func(v product.WorkspaceDirectoryListing) { seen = v.Revision })
	if e != nil || seen != "rev" || seen != v.Revision {
		t.Fatal(v, e)
	}
	if l.Client.Path() != link.Unix || (&Client{}).Path() != link.Direct || len(l.pool.idle) != 1 {
		t.Fatal("transport selection")
	}
	first := l.pool.idle[0]
	if _, e := l.Client.ListWorkspaceDirectoryProgress(ctx, "s", "b", ".", 1, func(product.WorkspaceDirectoryListing) {}); e != nil || len(l.pool.idle) != 1 || first != l.pool.idle[0] {
		t.Fatal("socket not reused", e)
	}
	watch, stop := context.WithCancel(ctx)
	e = l.Client.WatchWorkspaceFile(watch, "s", "b", "path", stop)
	if !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	select {
	case <-f.stopped:
		if len(l.pool.idle) != 0 {
			t.Fatal("recycled canceled watch")
		}
	default:
		t.Fatal("returned before watch owner")
	}
	if keep, e := l.Close(ctx); e != nil || keep {
		t.Fatal(e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestDesktopReceiptAndSkillData(t *testing.T) {
	start := product.TurnStart{TurnID: "turn", ExecutionID: "run", Done: make(chan error)}
	meta := map[string]any{"version": 1, "items": []any{true, nil, map[string]any{"n": int64(-7)}}}
	w := packet(nil)
	w.field(&start)
	w.field(&meta)
	if e := w.done(); e != nil {
		t.Fatal(e)
	}
	r := packet(w.buf.Bytes())
	var receipt product.TurnStart
	var got map[string]any
	r.field(&receipt)
	r.field(&got)
	if err := r.done(); err != nil || receipt.TurnID != "turn" || receipt.ExecutionID != "run" || receipt.Done != nil || !reflect.DeepEqual(got, meta) {
		t.Fatal(err, receipt, got)
	}
}

func desktopFieldNames(t *testing.T, v reflect.Value) []string {
	t.Helper()
	typ := v.Type()
	fieldPtrs := product.DesktopFields(v.Addr().Interface())
	seen := make(map[int]bool, len(fieldPtrs))
	names := make([]string, 0, len(fieldPtrs))
	for k, ptr := range fieldPtrs {
		addr := reflect.ValueOf(ptr).Pointer()
		found := -1
		for i := 0; i < typ.NumField(); i++ {
			if v.Field(i).UnsafeAddr() == addr {
				found = i
				break
			}
		}
		if found < 0 {
			t.Fatalf("%s: DesktopFields[%d] does not point to any field of %s", typ.Name(), k, typ.Name())
		}
		if seen[found] {
			t.Fatalf("%s: DesktopFields[%d] duplicates field %q", typ.Name(), k, typ.Field(found).Name)
		}
		seen[found] = true
		names = append(names, typ.Field(found).Name)
	}
	unexported := 0
	for i := 0; i < typ.NumField(); i++ {
		if !typ.Field(i).IsExported() {
			unexported++
		}
	}
	if len(names) != unexported {
		t.Fatalf("%s: DesktopFields returned %d fields %v, want %d unexported fields", typ.Name(), len(names), names, unexported)
	}
	return names
}

func desktopFieldCasesFromSource(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filepath.Join("..", "product", "desktop_fields.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse desktop_fields.go: %v", err)
	}
	var names []string
	ast.Inspect(file, func(n ast.Node) bool {
		cc, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, expr := range cc.List {
			star, ok := expr.(*ast.StarExpr)
			if !ok {
				continue
			}
			ident, ok := star.X.(*ast.Ident)
			if !ok {
				t.Fatalf("unexpected case expr %T in desktop_fields.go", star.X)
			}
			names = append(names, ident.Name)
		}
		return true
	})
	return names
}

func populateNonZero(t *testing.T, v reflect.Value, label string, seed *int, active map[reflect.Type]bool) {
	t.Helper()
	if !v.CanSet() {
		return
	}
	typ := v.Type()
	*seed++
	n := *seed
	switch typ {
	case clockType:
		v.Set(reflect.ValueOf(time.Date(2026, 12, 24, 1, 2, 3, n*1000+7, time.UTC)))
		return
	case pictureType:
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.Pix[0], img.Pix[1], img.Pix[2], img.Pix[3] = byte(n), byte(n+1), byte(n+2), 255
		v.Set(reflect.ValueOf(img))
		return
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		val := int64(n)
		if typ.Kind() == reflect.Int8 {
			val = int64((n-1)%100 + 1)
		}
		v.SetInt(val)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		val := uint64(n)
		if typ.Kind() == reflect.Uint8 {
			val = uint64((n-1)%200 + 1)
		}
		v.SetUint(val)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(n) + 0.25)
	case reflect.String:
		v.SetString(fmt.Sprintf("%s-%d", label, n))
	case reflect.Pointer:
		if active[typ.Elem()] {
			return
		}
		active[typ.Elem()] = true
		elem := reflect.New(typ.Elem())
		populateNonZero(t, elem.Elem(), label, seed, active)
		delete(active, typ.Elem())
		v.Set(elem)
	case reflect.Interface:
		if typ == reflect.TypeFor[any]() {
			v.Set(reflect.ValueOf(fmt.Sprintf("%s-%d", label, n)))
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			v.SetBytes([]byte(fmt.Sprintf("%s-%d", label, n)))
			return
		}
		if active[typ.Elem()] {
			return
		}
		active[typ.Elem()] = true
		s := reflect.MakeSlice(typ, 1, 1)
		populateNonZero(t, s.Index(0), label+"[0]", seed, active)
		delete(active, typ.Elem())
		v.Set(s)
	case reflect.Map:
		if active[typ.Elem()] {
			return
		}
		active[typ.Elem()] = true
		m := reflect.MakeMapWithSize(typ, 1)
		k := reflect.New(typ.Key()).Elem()
		ev := reflect.New(typ.Elem()).Elem()
		populateNonZero(t, k, label+".k", seed, active)
		populateNonZero(t, ev, label+".v", seed, active)
		delete(active, typ.Elem())
		m.SetMapIndex(k, ev)
		v.Set(m)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			populateNonZero(t, v.Index(i), fmt.Sprintf("%s[%d]", label, i), seed, active)
		}
	case reflect.Struct:
		for i := 0; i < typ.NumField(); i++ {
			f := v.Field(i)
			if f.CanInterface() {
				populateNonZero(t, f, label+"."+typ.Field(i).Name, seed, active)
			}
		}
		for i, ptr := range product.DesktopFields(v.Addr().Interface()) {
			populateNonZero(t, reflect.ValueOf(ptr).Elem(), fmt.Sprintf("%s.priv%d", label, i), seed, active)
		}
	}
}

func encodeStruct(t *testing.T, ptr any) []byte {
	t.Helper()
	w := packet(nil)
	w.field(ptr)
	if err := w.done(); err != nil {
		t.Fatalf("encode %T: %v", ptr, err)
	}
	return append([]byte(nil), w.buf.Bytes()...)
}

func TestDesktopFieldsNonZeroRoundTripAndOrder(t *testing.T) {
	traceChunkFields := product.DesktopFields(&product.TraceChunk{})
	traceEntryType := reflect.TypeOf(traceChunkFields[0]).Elem().Elem()
	traceAnchorType := reflect.TypeOf(traceChunkFields[1]).Elem().Elem()
	traceStartType := reflect.TypeOf(traceChunkFields[2]).Elem().Elem()
	traceProductRangeType := reflect.TypeOf(traceChunkFields[3]).Elem()

	cases := []struct {
		name       string
		typ        reflect.Type
		wantFields []string
	}{
		{"SessionProcess", reflect.TypeFor[product.SessionProcess](), []string{"childPath"}},
		{"TranscriptChunk", reflect.TypeFor[product.TranscriptChunk](), []string{"entries"}},
		{"TraceChunk", reflect.TypeFor[product.TraceChunk](), []string{"entries", "anchors", "starts", "product", "inherited"}},
		{"TraceCursor", reflect.TypeFor[product.TraceCursor](), []string{"product"}},
		{"traceProductRange", traceProductRangeType, []string{"low", "high", "start"}},
		{"traceEntry", traceEntryType, []string{"id", "sequence", "parent", "turn", "time", "kind", "namespace", "kindExt", "summary", "uri", "bytes", "requestID", "runID", "callID", "status", "startedAt", "endedAt"}},
		{"traceAnchor", traceAnchorType, []string{"native", "turn", "product"}},
		{"traceStart", traceStartType, []string{"turn", "product"}},
		{"TraceStep", reflect.TypeFor[product.TraceStep](), []string{"previousAudit"}},
		{"Subagent", reflect.TypeFor[product.Subagent](), []string{"activityTarget"}},
		{"WorkspaceExcerpt", reflect.TypeFor[product.WorkspaceExcerpt](), []string{"command"}},
		{"Interaction", reflect.TypeFor[product.Interaction](), []string{"path", "request", "question", "handle", "labels"}},
		{"EngineInteractionHandle", reflect.TypeFor[product.EngineInteractionHandle](), []string{"session", "branch", "request", "kind", "binding"}},
	}

	sourceCases := desktopFieldCasesFromSource(t)
	if len(cases) != len(sourceCases) {
		t.Fatalf("test covers %d DesktopFields cases, source has %d (%v)", len(cases), len(sourceCases), sourceCases)
	}
	var gotCases []string
	for _, tc := range cases {
		gotCases = append(gotCases, tc.name)
	}
	if !slices.Equal(gotCases, sourceCases) {
		t.Fatalf("test cases %v != desktop_fields.go cases %v", gotCases, sourceCases)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.typ.Name() != tc.name {
				t.Fatalf("type name = %q, want %q", tc.typ.Name(), tc.name)
			}

			want := reflect.New(tc.typ).Elem()
			gotNames := desktopFieldNames(t, want)
			if !slices.Equal(gotNames, tc.wantFields) {
				t.Fatalf("DesktopFields(%s) order/identity = %v, want %v", tc.name, gotNames, tc.wantFields)
			}

			seed := 0
			populateNonZero(t, want, tc.name, &seed, map[reflect.Type]bool{})
			wantFields := product.DesktopFields(want.Addr().Interface())
			for i, ptr := range wantFields {
				if reflect.ValueOf(ptr).Elem().IsZero() {
					t.Fatalf("%s.%s was not populated non-zero", tc.name, tc.wantFields[i])
				}
			}

			baseBytes := encodeStruct(t, want.Addr().Interface())
			r := packet(baseBytes)
			got := reflect.New(tc.typ).Elem()
			r.field(got.Addr().Interface())
			if err := r.done(); err != nil {
				t.Fatalf("decode %s: %v", tc.name, err)
			}
			if !reflect.DeepEqual(got.Interface(), want.Interface()) {
				t.Fatalf("round-trip mismatch for %s:\ngot:  %#v\nwant: %#v", tc.name, got.Interface(), want.Interface())
			}

			// Dropping/zeroing any single DesktopFields entry must change the wire bytes.
			for i := range wantFields {
				dropped := reflect.New(tc.typ).Elem()
				dropped.Set(want)
				df := reflect.ValueOf(product.DesktopFields(dropped.Addr().Interface())[i]).Elem()
				df.Set(reflect.Zero(df.Type()))
				if bytes.Equal(encodeStruct(t, dropped.Addr().Interface()), baseBytes) {
					t.Fatalf("%s: zeroing field %q did not change encoded bytes", tc.name, tc.wantFields[i])
				}
			}

			// Swapping any two DesktopFields entries of the same type must change the wire bytes
			// and decoded fields must remain distinct.
			gotFields := product.DesktopFields(got.Addr().Interface())
			for i := 0; i < len(wantFields); i++ {
				ti := reflect.ValueOf(wantFields[i]).Elem().Type()
				for j := i + 1; j < len(wantFields); j++ {
					tj := reflect.ValueOf(wantFields[j]).Elem().Type()
					if ti != tj {
						continue
					}
					gi := reflect.ValueOf(gotFields[i]).Elem().Interface()
					gj := reflect.ValueOf(gotFields[j]).Elem().Interface()
					if reflect.DeepEqual(gi, gj) {
						t.Fatalf("%s: decoded fields %q and %q unexpectedly equal (%#v)", tc.name, tc.wantFields[i], tc.wantFields[j], gi)
					}
					swapped := reflect.New(tc.typ).Elem()
					swapped.Set(want)
					sf := product.DesktopFields(swapped.Addr().Interface())
					a := reflect.ValueOf(sf[i]).Elem()
					b := reflect.ValueOf(sf[j]).Elem()
					tmp := reflect.New(ti).Elem()
					tmp.Set(a)
					a.Set(b)
					b.Set(tmp)
					if bytes.Equal(encodeStruct(t, swapped.Addr().Interface()), baseBytes) {
						t.Fatalf("%s: swapping %q and %q did not change encoded bytes", tc.name, tc.wantFields[i], tc.wantFields[j])
					}
				}
			}
		})
	}
}

func TestIndirectAllocationBudget(t *testing.T) {
	data := []byte{}
	v := []*[]byte{&data}
	w := packet(nil)
	w.field(&v)
	var got []*[]byte
	r := packet(w.buf.Bytes())
	r.budget = 10 // covers the slot but not the slice header behind it
	r.field(&got)
	if r.done() == nil || len(got) != 1 || got[0] != nil {
		t.Fatal("allocated past pointer budget")
	}
}
