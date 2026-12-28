package desktopapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/product"
)

// HandshakeSchemaFingerprint hashes the positional wire layout of the handshake
// envelope (welcome + Description). Keeping this layout stable lets mismatched
// desktop and Hub builds cleanly decode welcome.Problem before rejecting.
func HandshakeSchemaFingerprint() string {
	var b strings.Builder
	seen := map[reflect.Type]int{}
	b.WriteString("handshake-v1\n")
	writeWireType(&b, reflect.TypeFor[welcome](), seen)
	b.WriteByte('\n')
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// WireSchemaFingerprint computes a deterministic SHA-256 over the entire
// positional IPC contract: every registered method ID, its exact parameter and
// return types, every reachable positional-encoded struct field (including
// product.DesktopFields unexported projections), metadataKinds, and the
// handshake envelope. Any layout or method-table shift changes this digest.
func WireSchemaFingerprint() string {
	var b strings.Builder
	seen := map[reflect.Type]int{}

	b.WriteString("handshake:\n")
	writeWireType(&b, reflect.TypeFor[welcome](), seen)
	b.WriteByte('\n')

	b.WriteString("metadataKinds:\n")
	for i, kt := range metadataKinds {
		fmt.Fprintf(&b, "%d:", i)
		writeWireType(&b, kt, seen)
		b.WriteByte('\n')
	}

	type methodEntry struct {
		id   uint64
		name string
		typ  reflect.Type
	}
	var methods []methodEntry
	clientType := reflect.TypeFor[Client]()
	for i := 0; i < clientType.NumField(); i++ {
		f := clientType.Field(i)
		if f.Type.Kind() != reflect.Interface {
			continue
		}
		for j := 0; j < f.Type.NumMethod(); j++ {
			m := f.Type.Method(j)
			name := f.Name + "." + m.Name
			if id := methodIDs[name]; id != 0 {
				methods = append(methods, methodEntry{id: id, name: name, typ: m.Type})
			}
		}
	}
	sort.Slice(methods, func(i, j int) bool { return methods[i].id < methods[j].id })

	b.WriteString("methods:\n")
	for _, m := range methods {
		fmt.Fprintf(&b, "%d:%s(", m.id, m.name)
		for k := 0; k < m.typ.NumIn(); k++ {
			if k > 0 {
				b.WriteByte(',')
			}
			writeWireType(&b, m.typ.In(k), seen)
		}
		b.WriteString(")->(")
		for k := 0; k < m.typ.NumOut(); k++ {
			if k > 0 {
				b.WriteByte(',')
			}
			writeWireType(&b, m.typ.Out(k), seen)
		}
		b.WriteString(")\n")
	}

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func writeWireType(b *strings.Builder, t reflect.Type, seen map[reflect.Type]int) {
	if t == nil {
		b.WriteString("nil")
		return
	}
	if t == reflect.TypeFor[product.TurnStart]() {
		b.WriteString("special:TurnStart{TurnID:string,ExecutionID:string}")
		return
	}
	if t == clockType {
		b.WriteString("special:time.Time")
		return
	}
	if t == pictureType {
		b.WriteString("special:image.Image")
		return
	}
	if t.PkgPath() == "context" && t.Name() == "Context" {
		b.WriteString("special:context.Context")
		return
	}
	if t == reflect.TypeFor[error]() {
		b.WriteString("special:error")
		return
	}
	switch t.Kind() {
	case reflect.Pointer:
		b.WriteByte('*')
		writeWireType(b, t.Elem(), seen)
	case reflect.Slice:
		b.WriteString("[]")
		writeWireType(b, t.Elem(), seen)
	case reflect.Array:
		fmt.Fprintf(b, "[%d]", t.Len())
		writeWireType(b, t.Elem(), seen)
	case reflect.Map:
		b.WriteString("map[")
		writeWireType(b, t.Key(), seen)
		b.WriteByte(']')
		writeWireType(b, t.Elem(), seen)
	case reflect.Func:
		b.WriteString("func(")
		for i := 0; i < t.NumIn(); i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			writeWireType(b, t.In(i), seen)
		}
		b.WriteString(")->(")
		for i := 0; i < t.NumOut(); i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			writeWireType(b, t.Out(i), seen)
		}
		b.WriteByte(')')
	case reflect.Struct:
		if id, ok := seen[t]; ok {
			fmt.Fprintf(b, "ref#%d(%s.%s)", id, t.PkgPath(), t.Name())
			return
		}
		id := len(seen) + 1
		seen[t] = id
		fmt.Fprintf(b, "struct#%d(%s.%s){", id, t.PkgPath(), t.Name())
		hidden := false
		first := true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				hidden = true
				continue
			}
			if !first {
				b.WriteByte(';')
			}
			first = false
			fmt.Fprintf(b, "%s:", f.Name)
			writeWireType(b, f.Type, seen)
		}
		if hidden {
			sample := reflect.New(t).Interface()
			extra := product.DesktopFields(sample)
			fmt.Fprintf(b, ";desktopFields(%d):", len(extra))
			for idx, ptr := range extra {
				if idx > 0 {
					b.WriteByte(',')
				}
				writeWireType(b, reflect.TypeOf(ptr).Elem(), seen)
			}
		}
		b.WriteByte('}')
	default:
		if t.PkgPath() != "" {
			fmt.Fprintf(b, "%s.%s(%s)", t.PkgPath(), t.Name(), t.Kind())
		} else {
			b.WriteString(t.String())
		}
	}
}
