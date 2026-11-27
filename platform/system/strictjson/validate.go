// INPUT: Bounded JSON bytes and an optional concrete transport DTO type
// OUTPUT: Validate, ValidateObject and single-pass DecodeObject rejecting malformed Unicode, duplicate keys, excessive depth and ambiguous fields
// POS: [platform / pure helper] Shared bounded JSON validation independent of OS resources, products, execution and model conversion
package strictjson

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// DecodeOptions configures single-pass strict object validation and decoding.
type DecodeOptions struct {
	MaxBytes   int
	Allowed    map[string]bool
	Required   []string
	RejectNull bool
}

type structFieldInfo struct {
	index int
	typ   reflect.Type
}

var (
	rawMessageType      = reflect.TypeFor[json.RawMessage]()
	jsonUnmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	structFieldCache    sync.Map // map[reflect.Type]structFields
)

type structFields struct {
	fields map[string]structFieldInfo
	err    error
}

// structFieldsFor fails closed on tag forms whose encoding/json meaning the
// strict key check does not model: promoted embedded fields, ",string" and "-,".
func structFieldsFor(t reflect.Type) (map[string]structFieldInfo, error) {
	if cached, ok := structFieldCache.Load(t); ok {
		entry := cached.(structFields)
		return entry.fields, entry.err
	}
	fields := make(map[string]structFieldInfo, t.NumField())
	var err error
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if field.Anonymous {
			err = errors.New("unsupported embedded DTO field")
			break
		}
		if field.PkgPath != "" {
			continue
		}
		name, options, _ := strings.Cut(tag, ",")
		if name == "-" {
			err = errors.New("unsupported literal \"-\" DTO field name")
			break
		}
		if hasTagOption(options, "string") {
			err = errors.New("unsupported string-encoded DTO field")
			break
		}
		if name == "" {
			name = field.Name
		}
		fields[name] = structFieldInfo{index: i, typ: field.Type}
	}
	if err != nil {
		fields = nil
	}
	actual, _ := structFieldCache.LoadOrStore(t, structFields{fields: fields, err: err})
	entry := actual.(structFields)
	return entry.fields, entry.err
}

func hasTagOption(options, option string) bool {
	for options != "" {
		var current string
		current, options, _ = strings.Cut(options, ",")
		if current == option {
			return true
		}
	}
	return false
}

// DecodeObject validates raw UTF-8/Surrogates, depth <= 64, duplicate keys,
// unknown/disallowed/null/missing fields and decodes into T in one parse pass.
func DecodeObject[T any](raw []byte, opts DecodeOptions) (T, error) {
	var zero T
	if opts.MaxBytes > 0 && len(raw) > opts.MaxBytes {
		return zero, errors.New("JSON input exceeds byte limit")
	}
	if !wire.ValidJSON(raw) {
		return zero, errors.New("invalid JSON or Unicode")
	}
	rt := reflect.TypeFor[T]()
	if rt.Kind() != reflect.Struct {
		return zero, errors.New("concrete object DTO required")
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return zero, errors.New("object required")
	}
	var out T
	p := jsonParser{data: raw}
	if err := p.decodeObject(reflect.ValueOf(&out).Elem(), 0, &opts); err != nil {
		return zero, err
	}
	p.skipWS()
	if p.pos != len(p.data) {
		return zero, errors.New("trailing JSON")
	}
	return out, nil
}

type jsonParser struct {
	data []byte
	pos  int
}

func (p *jsonParser) skipWS() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\r', '\n':
			p.pos++
		default:
			return
		}
	}
}

func (p *jsonParser) peekNull() bool {
	return p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "null"
}

func (p *jsonParser) readStringBytes() (start, end int, hasEscape bool, err error) {
	p.skipWS()
	if p.pos >= len(p.data) || p.data[p.pos] != '"' {
		return 0, 0, false, errors.New("expected JSON string")
	}
	start = p.pos
	p.pos++
	for p.pos < len(p.data) {
		b := p.data[p.pos]
		if b == '\\' {
			hasEscape = true
			p.pos += 2
			continue
		}
		if b == '"' {
			p.pos++
			return start, p.pos, hasEscape, nil
		}
		p.pos++
	}
	return 0, 0, false, errors.New("unterminated JSON string")
}

func (p *jsonParser) readString() (string, error) {
	start, end, hasEscape, err := p.readStringBytes()
	if err != nil {
		return "", err
	}
	if !hasEscape {
		return string(p.data[start+1 : end-1]), nil
	}
	var s string
	if err := json.Unmarshal(p.data[start:end], &s); err != nil {
		return "", err
	}
	return s, nil
}

func (p *jsonParser) readBool() (bool, error) {
	p.skipWS()
	if p.pos+4 <= len(p.data) && string(p.data[p.pos:p.pos+4]) == "true" {
		p.pos += 4
		return true, nil
	}
	if p.pos+5 <= len(p.data) && string(p.data[p.pos:p.pos+5]) == "false" {
		p.pos += 5
		return false, nil
	}
	return false, errors.New("expected JSON boolean")
}

func (p *jsonParser) readNumberSlice() ([]byte, error) {
	p.skipWS()
	if p.pos >= len(p.data) {
		return nil, errors.New("expected JSON number")
	}
	first := p.data[p.pos]
	if first != '-' && (first < '0' || first > '9') {
		return nil, errors.New("expected JSON number")
	}
	start := p.pos
	p.pos++
	for p.pos < len(p.data) {
		b := p.data[p.pos]
		if (b >= '0' && b <= '9') || b == '-' || b == '+' || b == '.' || b == 'e' || b == 'E' {
			p.pos++
			continue
		}
		break
	}
	return p.data[start:p.pos], nil
}

func (p *jsonParser) walkRaw(depth int) error {
	if depth > 64 {
		return errors.New("JSON nesting exceeds transport limit")
	}
	p.skipWS()
	if p.pos >= len(p.data) {
		return errors.New("unexpected end of JSON")
	}
	switch p.data[p.pos] {
	case '{':
		p.pos++
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == '}' {
			p.pos++
			return nil
		}
		seen := make(map[string]bool)
		for {
			key, err := p.readString()
			if err != nil {
				return err
			}
			if seen[key] {
				return errors.New("duplicate JSON key")
			}
			seen[key] = true
			p.skipWS()
			if p.pos >= len(p.data) || p.data[p.pos] != ':' {
				return errors.New("expected ':' in JSON object")
			}
			p.pos++
			if err := p.walkRaw(depth + 1); err != nil {
				return err
			}
			p.skipWS()
			if p.pos >= len(p.data) {
				return errors.New("invalid JSON object")
			}
			if p.data[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.data[p.pos] == '}' {
				p.pos++
				return nil
			}
			return errors.New("invalid JSON object")
		}
	case '[':
		p.pos++
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == ']' {
			p.pos++
			return nil
		}
		for {
			if err := p.walkRaw(depth + 1); err != nil {
				return err
			}
			p.skipWS()
			if p.pos >= len(p.data) {
				return errors.New("invalid JSON array")
			}
			if p.data[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.data[p.pos] == ']' {
				p.pos++
				return nil
			}
			return errors.New("invalid JSON array")
		}
	case '"':
		_, _, _, err := p.readStringBytes()
		return err
	case 't':
		if p.pos+4 > len(p.data) || string(p.data[p.pos:p.pos+4]) != "true" {
			return errors.New("invalid JSON literal")
		}
		p.pos += 4
		return nil
	case 'f':
		if p.pos+5 > len(p.data) || string(p.data[p.pos:p.pos+5]) != "false" {
			return errors.New("invalid JSON literal")
		}
		p.pos += 5
		return nil
	case 'n':
		if !p.peekNull() {
			return errors.New("invalid JSON literal")
		}
		p.pos += 4
		return nil
	default:
		_, err := p.readNumberSlice()
		return err
	}
}

func (p *jsonParser) decodeObject(dst reflect.Value, depth int, opts *DecodeOptions) error {
	if depth > 64 {
		return errors.New("JSON nesting exceeds transport limit")
	}
	p.skipWS()
	if p.pos >= len(p.data) || p.data[p.pos] != '{' {
		return errors.New("object required")
	}
	p.pos++
	p.skipWS()
	fields, err := structFieldsFor(dst.Type())
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(fields))
	if p.pos < len(p.data) && p.data[p.pos] == '}' {
		p.pos++
		if opts != nil {
			for _, req := range opts.Required {
				if !seen[req] {
					return errors.New("required JSON field missing")
				}
			}
		}
		return nil
	}
	for {
		key, err := p.readString()
		if err != nil {
			return err
		}
		if seen[key] {
			return errors.New("duplicate JSON key")
		}
		seen[key] = true
		if opts != nil && opts.Allowed != nil && !opts.Allowed[key] {
			return errors.New("disallowed JSON field")
		}
		info, exists := fields[key]
		if !exists {
			return errors.New("unknown or incorrectly cased JSON key")
		}
		p.skipWS()
		if p.pos >= len(p.data) || p.data[p.pos] != ':' {
			return errors.New("expected ':' in JSON object")
		}
		p.pos++
		p.skipWS()
		if opts != nil && opts.RejectNull && p.peekNull() {
			return errors.New("null JSON field not allowed")
		}
		if err := p.decodeValue(dst.Field(info.index), depth+1); err != nil {
			return err
		}
		p.skipWS()
		if p.pos >= len(p.data) {
			return errors.New("invalid JSON object")
		}
		if p.data[p.pos] == ',' {
			p.pos++
			continue
		}
		if p.data[p.pos] == '}' {
			p.pos++
			break
		}
		return errors.New("invalid JSON object")
	}
	if opts != nil {
		for _, req := range opts.Required {
			if !seen[req] {
				return errors.New("required JSON field missing")
			}
		}
	}
	return nil
}

func (p *jsonParser) decodeValue(dst reflect.Value, depth int) error {
	if depth > 64 {
		return errors.New("JSON nesting exceeds transport limit")
	}
	p.skipWS()
	if p.pos >= len(p.data) {
		return errors.New("unexpected end of JSON")
	}
	if dst.Type() == rawMessageType {
		start := p.pos
		if err := p.walkRaw(depth); err != nil {
			return err
		}
		dst.SetBytes(append([]byte(nil), p.data[start:p.pos]...))
		return nil
	}
	if dst.Kind() == reflect.Pointer {
		if p.peekNull() {
			p.pos += 4
			return nil
		}
		elem := reflect.New(dst.Type().Elem())
		if err := p.decodeValue(elem.Elem(), depth); err != nil {
			return err
		}
		dst.Set(elem)
		return nil
	}
	if dst.CanAddr() && (dst.Kind() == reflect.Interface || dst.Addr().Type().Implements(jsonUnmarshalerType) || dst.Addr().Type().Implements(textUnmarshalerType)) {
		start := p.pos
		if err := p.walkRaw(depth); err != nil {
			return err
		}
		return json.Unmarshal(p.data[start:p.pos], dst.Addr().Interface())
	}
	if p.peekNull() {
		p.pos += 4
		return nil
	}
	switch dst.Kind() {
	case reflect.Struct:
		// DecodeOptions name top-level keys only; nested objects keep strict key
		// checks but accept null like encoding/json.
		return p.decodeObject(dst, depth, nil)
	case reflect.Slice:
		if dst.Type().Elem().Kind() == reflect.Uint8 {
			start, end, _, err := p.readStringBytes()
			if err != nil {
				return err
			}
			return json.Unmarshal(p.data[start:end], dst.Addr().Interface())
		}
		if p.data[p.pos] != '[' {
			return errors.New("expected JSON array")
		}
		p.pos++
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == ']' {
			p.pos++
			dst.Set(reflect.MakeSlice(dst.Type(), 0, 0))
			return nil
		}
		slice := reflect.MakeSlice(dst.Type(), 0, 4)
		for {
			elem := reflect.New(dst.Type().Elem()).Elem()
			if err := p.decodeValue(elem, depth+1); err != nil {
				return err
			}
			slice = reflect.Append(slice, elem)
			p.skipWS()
			if p.pos >= len(p.data) {
				return errors.New("invalid JSON array")
			}
			if p.data[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.data[p.pos] == ']' {
				p.pos++
				dst.Set(slice)
				return nil
			}
			return errors.New("invalid JSON array")
		}
	case reflect.Array:
		if p.data[p.pos] != '[' {
			return errors.New("expected JSON array")
		}
		p.pos++
		p.skipWS()
		if p.pos < len(p.data) && p.data[p.pos] == ']' {
			p.pos++
			return nil
		}
		index := 0
		for {
			if index < dst.Len() {
				if err := p.decodeValue(dst.Index(index), depth+1); err != nil {
					return err
				}
			} else {
				if err := p.walkRaw(depth + 1); err != nil {
					return err
				}
			}
			index++
			p.skipWS()
			if p.pos >= len(p.data) {
				return errors.New("invalid JSON array")
			}
			if p.data[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.data[p.pos] == ']' {
				p.pos++
				return nil
			}
			return errors.New("invalid JSON array")
		}
	case reflect.Map:
		if dst.Type().Key().Kind() != reflect.String {
			return errors.New("map key must be string")
		}
		if p.data[p.pos] != '{' {
			return errors.New("expected JSON object")
		}
		p.pos++
		p.skipWS()
		m := reflect.MakeMap(dst.Type())
		if p.pos < len(p.data) && p.data[p.pos] == '}' {
			p.pos++
			dst.Set(m)
			return nil
		}
		seen := make(map[string]bool)
		for {
			key, err := p.readString()
			if err != nil {
				return err
			}
			if seen[key] {
				return errors.New("duplicate JSON key")
			}
			seen[key] = true
			p.skipWS()
			if p.pos >= len(p.data) || p.data[p.pos] != ':' {
				return errors.New("expected ':' in JSON object")
			}
			p.pos++
			elem := reflect.New(dst.Type().Elem()).Elem()
			if err := p.decodeValue(elem, depth+1); err != nil {
				return err
			}
			m.SetMapIndex(reflect.ValueOf(key).Convert(dst.Type().Key()), elem)
			p.skipWS()
			if p.pos >= len(p.data) {
				return errors.New("invalid JSON object")
			}
			if p.data[p.pos] == ',' {
				p.pos++
				continue
			}
			if p.data[p.pos] == '}' {
				p.pos++
				dst.Set(m)
				return nil
			}
			return errors.New("invalid JSON object")
		}
	case reflect.String:
		s, err := p.readString()
		if err != nil {
			return err
		}
		dst.SetString(s)
		return nil
	case reflect.Bool:
		b, err := p.readBool()
		if err != nil {
			return err
		}
		dst.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		num, err := p.readNumberSlice()
		if err != nil {
			return err
		}
		v, err := strconv.ParseInt(string(num), 10, dst.Type().Bits())
		if err != nil || dst.OverflowInt(v) {
			return errors.New("invalid integer JSON value")
		}
		dst.SetInt(v)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		num, err := p.readNumberSlice()
		if err != nil {
			return err
		}
		v, err := strconv.ParseUint(string(num), 10, dst.Type().Bits())
		if err != nil || dst.OverflowUint(v) {
			return errors.New("invalid unsigned integer JSON value")
		}
		dst.SetUint(v)
		return nil
	case reflect.Float32, reflect.Float64:
		num, err := p.readNumberSlice()
		if err != nil {
			return err
		}
		v, err := strconv.ParseFloat(string(num), dst.Type().Bits())
		if err != nil || dst.OverflowFloat(v) {
			return errors.New("invalid float JSON value")
		}
		dst.SetFloat(v)
		return nil
	default:
		return errors.New("unsupported DTO field type")
	}
}

func ValidateObject(data []byte, out any) error {
	if !wire.ValidJSON(data) {
		return errors.New("invalid JSON or Unicode")
	}

	t := reflect.TypeOf(out)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return errors.New("concrete object DTO required")
	}
	if len(data) == 0 || bytes.TrimSpace(data)[0] != '{' {
		return errors.New("object required")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := walkJSON(decoder, t.Elem(), 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}

func walkJSON(decoder *json.Decoder, t reflect.Type, depth int) error {
	if depth > 64 {
		return errors.New("JSON nesting exceeds transport limit")
	}
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		var fields map[string]structFieldInfo
		if t != nil && t.Kind() == reflect.Struct {
			if fields, err = structFieldsFor(t); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok || seen[key] {
				return errors.New("duplicate JSON key")
			}
			seen[key] = true
			var child reflect.Type
			if fields != nil {
				info, exists := fields[key]
				if !exists {
					return errors.New("unknown or incorrectly cased JSON key")
				}
				child = info.typ
			} else if t != nil && t.Kind() == reflect.Map {
				child = t.Elem()
			}
			if err = walkJSON(decoder, child, depth+1); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim('}') {
			return errors.New("invalid JSON object")
		}
	case '[':
		var child reflect.Type
		if t != nil && (t.Kind() == reflect.Array || t.Kind() == reflect.Slice) {
			child = t.Elem()
		}
		for decoder.More() {
			if err := walkJSON(decoder, child, depth+1); err != nil {
				return err
			}
		}
		end, err := decoder.Token()
		if err != nil || end != json.Delim(']') {
			return errors.New("invalid JSON array")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}

// Validate accepts an object-shaped protocol document without imposing a DTO
// schema. Unknown protocol fields stay available to the conversion-loss gate.
func Validate(data []byte) error {
	if !wire.ValidJSON(data) || len(bytes.TrimSpace(data)) == 0 || bytes.TrimSpace(data)[0] != '{' {
		return errors.New("valid JSON object required")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := walkJSON(decoder, nil, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("trailing JSON")
	}
	return nil
}
