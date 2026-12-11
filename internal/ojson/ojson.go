// Package ojson decodes and encodes JSON while preserving the order of
// object keys.
//
// The standard library decodes objects into Go maps, which lose the order in
// which the server (or the user) wrote the keys. A command line client wants
// to print responses the way the API returned them and to send request bodies
// the way the user typed them, so objects are decoded into *Map instead.
//
// Decoded values are one of: *Map, []any, string, json.Number, bool or nil.
package ojson

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
)

// Map is a JSON object that remembers the insertion order of its keys.
type Map struct {
	keys []string
	vals map[string]any
}

// NewMap returns an empty Map.
func NewMap() *Map {
	return &Map{vals: map[string]any{}}
}

// Set stores v under key, keeping the original position of an existing key.
func (m *Map) Set(key string, v any) {
	if _, ok := m.vals[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.vals[key] = v
}

// Get returns the value stored under key.
func (m *Map) Get(key string) (any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m.vals[key]
	return v, ok
}

// Has reports whether key is present.
func (m *Map) Has(key string) bool {
	_, ok := m.Get(key)
	return ok
}

// Delete removes key if present.
func (m *Map) Delete(key string) {
	if m == nil {
		return
	}
	if _, ok := m.vals[key]; !ok {
		return
	}
	delete(m.vals, key)
	for i, k := range m.keys {
		if k == key {
			m.keys = append(m.keys[:i], m.keys[i+1:]...)
			break
		}
	}
}

// Keys returns the keys in insertion order. The slice must not be modified.
func (m *Map) Keys() []string {
	if m == nil {
		return nil
	}
	return m.keys
}

// SortedKeys returns a sorted copy of the keys.
func (m *Map) SortedKeys() []string {
	if m == nil {
		return nil
	}
	out := append([]string(nil), m.keys...)
	sort.Strings(out)
	return out
}

// Len returns the number of keys.
func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}

// Decode parses a single JSON document.
func Decode(data []byte) (any, error) {
	if !json.Valid(data) {
		// Let the standard library word the syntax error.
		var discard any
		if err := json.Unmarshal(data, &discard); err != nil {
			return nil, err
		}
		return nil, errors.New("invalid JSON")
	}
	p := parser{data: data}
	return p.value(), nil
}

// parser walks a document already known to be valid JSON, which keeps it
// short and several times faster than the token API of encoding/json.
type parser struct {
	data []byte
	pos  int
}

func (p *parser) skipSpace() {
	for p.pos < len(p.data) {
		switch p.data[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) value() any {
	p.skipSpace()
	switch p.data[p.pos] {
	case '{':
		p.pos++
		m := NewMap()
		p.skipSpace()
		if p.data[p.pos] == '}' {
			p.pos++
			return m
		}
		for {
			p.skipSpace()
			key := p.str()
			p.skipSpace()
			p.pos++ // ':'
			m.Set(key, p.value())
			p.skipSpace()
			p.pos++ // ',' or '}'
			if p.data[p.pos-1] == '}' {
				return m
			}
		}
	case '[':
		p.pos++
		arr := []any{}
		p.skipSpace()
		if p.data[p.pos] == ']' {
			p.pos++
			return arr
		}
		for {
			arr = append(arr, p.value())
			p.skipSpace()
			p.pos++ // ',' or ']'
			if p.data[p.pos-1] == ']' {
				return arr
			}
		}
	case '"':
		return p.str()
	case 't':
		p.pos += len("true")
		return true
	case 'f':
		p.pos += len("false")
		return false
	case 'n':
		p.pos += len("null")
		return nil
	}
	start := p.pos
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if (c < '0' || c > '9') && c != '-' && c != '+' && c != '.' && c != 'e' && c != 'E' {
			break
		}
		p.pos++
	}
	return json.Number(p.data[start:p.pos])
}

func (p *parser) str() string {
	start := p.pos + 1
	i := start
	escaped := false
	for p.data[i] != '"' {
		if p.data[i] == '\\' {
			escaped = true
			i++
		}
		i++
	}
	p.pos = i + 1
	if !escaped {
		return string(p.data[start:i])
	}
	var s string
	_ = json.Unmarshal(p.data[start-1:i+1], &s)
	return s
}

// Marshal encodes v as JSON. A non-empty indent produces a multi-line
// document; objects keep their key order (*Map) or are sorted (Go maps).
func Marshal(v any, indent string) ([]byte, error) {
	var b bytes.Buffer
	if err := write(&b, v, indent, 0); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func write(b *bytes.Buffer, v any, indent string, depth int) error {
	switch t := v.(type) {
	case *Map:
		return writeObject(b, t.Keys(), func(k string) any { x, _ := t.Get(k); return x }, indent, depth)
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return writeObject(b, keys, func(k string) any { return t[k] }, indent, depth)
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return nil
		}
		b.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, indent, depth+1)
			if err := write(b, item, indent, depth+1); err != nil {
				return err
			}
		}
		newline(b, indent, depth)
		b.WriteByte(']')
		return nil
	default:
		return writeScalar(b, v)
	}
}

func writeObject(b *bytes.Buffer, keys []string, get func(string) any, indent string, depth int) error {
	if len(keys) == 0 {
		b.WriteString("{}")
		return nil
	}
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		newline(b, indent, depth+1)
		if err := writeScalar(b, k); err != nil {
			return err
		}
		b.WriteByte(':')
		if indent != "" {
			b.WriteByte(' ')
		}
		if err := write(b, get(k), indent, depth+1); err != nil {
			return err
		}
	}
	newline(b, indent, depth)
	b.WriteByte('}')
	return nil
}

func newline(b *bytes.Buffer, indent string, depth int) {
	if indent == "" {
		return
	}
	b.WriteByte('\n')
	b.WriteString(strings.Repeat(indent, depth))
}

func writeScalar(b *bytes.Buffer, v any) error {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	b.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
	return nil
}

// maxSafeInteger bounds the integers a float64 represents exactly: from 2^53
// on, neighbouring integers collapse into the same float.
const maxSafeInteger = 1 << 53

// ToPlain converts a decoded value into the plain Go types expected by
// generic libraries (map[string]any, []any, float64, string, bool, nil).
// Integers too large for a float64 are kept as strings rather than rounded.
func ToPlain(v any) any {
	switch t := v.(type) {
	case *Map:
		out := make(map[string]any, t.Len())
		for _, k := range t.Keys() {
			x, _ := t.Get(k)
			out[k] = ToPlain(x)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = ToPlain(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = ToPlain(x)
		}
		return out
	case json.Number:
		f, err := t.Float64()
		if err != nil || math.IsInf(f, 0) {
			return t.String()
		}
		if !strings.ContainsAny(t.String(), ".eE") && math.Abs(f) >= maxSafeInteger {
			return t.String()
		}
		return f
	default:
		return v
	}
}

// FromPlain converts plain Go maps back into *Map values, with sorted keys.
func FromPlain(v any) any {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		m := NewMap()
		for _, k := range keys {
			m.Set(k, FromPlain(t[k]))
		}
		return m
	case *Map:
		m := NewMap()
		for _, k := range t.Keys() {
			x, _ := t.Get(k)
			m.Set(k, FromPlain(x))
		}
		return m
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = FromPlain(x)
		}
		return out
	default:
		return v
	}
}
