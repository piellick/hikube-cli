// Package params turns command line option values into the typed JSON values
// the API expects: shorthand syntax, inline JSON, file:// references, type
// coercion and validation against the API model.
package params

import (
	"fmt"
	"strings"

	"github.com/piellick/hikube-cli/internal/ojson"
)

// ParseShorthand parses the shorthand syntax of the AWS CLI for structures
// and maps:
//
//	name=data,size=50                     {"name": "data", "size": "50"}
//	subnets=a,b,c                         {"subnets": ["a", "b", "c"]}
//	ports=[22,443]                        {"ports": ["22", "443"]}
//	firewall={enabled=true,ports=[22]}    nested structure
//	comment="hello, world"                quoted value
//
// Every scalar comes out as a string; Coerce converts them to the types of
// the API model afterwards.
func ParseShorthand(input string) (*ojson.Map, error) {
	p := &shorthand{in: []rune(input)}
	m, err := p.parameter(0)
	if err != nil {
		return nil, err
	}
	return m, nil
}

// ShorthandError reports where the shorthand syntax stopped making sense.
type ShorthandError struct {
	Input    string
	Pos      int
	Expected string
	Received string
}

func (e *ShorthandError) Error() string {
	return fmt.Sprintf("Expected: '%s', received: '%s' for input:\n%s\n%s^",
		e.Expected, e.Received, e.Input, strings.Repeat(" ", e.Pos))
}

type shorthand struct {
	in  []rune
	pos int
}

func (p *shorthand) eof() bool  { return p.pos >= len(p.in) }
func (p *shorthand) peek() rune { return p.in[p.pos] }

func (p *shorthand) skipSpace() {
	for !p.eof() && (p.peek() == ' ' || p.peek() == '\t' || p.peek() == '\n' || p.peek() == '\r') {
		p.pos++
	}
}

func (p *shorthand) fail(expected string) error {
	received := "EOF"
	if !p.eof() {
		received = string(p.peek())
	}
	return &ShorthandError{Input: string(p.in), Pos: p.pos, Expected: expected, Received: received}
}

func (p *shorthand) expect(r rune) error {
	p.skipSpace()
	if p.eof() || p.peek() != r {
		return p.fail(string(r))
	}
	p.pos++
	p.skipSpace()
	return nil
}

func isKeyRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return strings.ContainsRune("-_.#/:", r)
}

// parameter = keyval *("," keyval), up to the end of input or to closer.
func (p *shorthand) parameter(closer rune) (*ojson.Map, error) {
	m := ojson.NewMap()
	for {
		p.skipSpace()
		start := p.pos
		for !p.eof() && isKeyRune(p.peek()) {
			p.pos++
		}
		if p.pos == start {
			return nil, p.fail("<key>")
		}
		key := string(p.in[start:p.pos])
		if err := p.expect('='); err != nil {
			return nil, err
		}
		val, err := p.values(closer)
		if err != nil {
			return nil, err
		}
		m.Set(key, val)
		p.skipSpace()
		if p.eof() || (closer != 0 && p.peek() == closer) {
			return m, nil
		}
		if err := p.expect(','); err != nil {
			return nil, err
		}
	}
}

func (p *shorthand) values(closer rune) (any, error) {
	if p.eof() {
		return "", nil
	}
	switch p.peek() {
	case '[':
		return p.list()
	case '{':
		return p.hash()
	}
	return p.csv(closer)
}

// list = "[" [value *("," value)] "]"
func (p *shorthand) list() (any, error) {
	p.pos++ // '['
	out := []any{}
	for {
		p.skipSpace()
		if p.eof() {
			return nil, p.fail("]")
		}
		if p.peek() == ']' {
			p.pos++
			return out, nil
		}
		var (
			v   any
			err error
		)
		switch p.peek() {
		case '[':
			v, err = p.list()
		case '{':
			v, err = p.hash()
		default:
			v, err = p.scalar(']')
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.skipSpace()
		if !p.eof() && p.peek() == ',' {
			p.pos++
			continue
		}
		if p.eof() || p.peek() != ']' {
			return nil, p.fail("]")
		}
	}
}

// hash = "{" [parameter] "}"
func (p *shorthand) hash() (any, error) {
	p.pos++ // '{'
	p.skipSpace()
	if !p.eof() && p.peek() == '}' {
		p.pos++
		return ojson.NewMap(), nil
	}
	m, err := p.parameter('}')
	if err != nil {
		return nil, err
	}
	if p.eof() || p.peek() != '}' {
		return nil, p.fail("}")
	}
	p.pos++
	return m, nil
}

// csv parses "a" or "a,b,c". A comma followed by "key=" ends the list: it
// introduces the next member of the enclosing structure.
func (p *shorthand) csv(closer rune) (any, error) {
	first, err := p.scalar(closer)
	if err != nil {
		return nil, err
	}
	list := []any{first}
	for {
		p.skipSpace()
		if p.eof() || p.peek() != ',' {
			break
		}
		comma := p.pos
		p.pos++
		p.skipSpace()
		if p.atKey() {
			p.pos = comma
			break
		}
		if p.eof() || p.peek() == ',' || (closer != 0 && p.peek() == closer) {
			return nil, p.fail("<value>") // "a=1," and "a=1,,b=2"
		}
		v, err := p.scalar(closer)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	if len(list) == 1 {
		return first, nil
	}
	return list, nil
}

// atKey reports whether the input continues with "key=".
func (p *shorthand) atKey() bool {
	i := p.pos
	for i < len(p.in) && isKeyRune(p.in[i]) {
		i++
	}
	if i == p.pos {
		return false
	}
	for i < len(p.in) && (p.in[i] == ' ' || p.in[i] == '\t') {
		i++
	}
	return i < len(p.in) && p.in[i] == '='
}

// scalar reads a quoted string, or raw text up to the next comma or closer.
// "\," stands for a literal comma in raw text.
func (p *shorthand) scalar(closer rune) (string, error) {
	if !p.eof() && (p.peek() == '\'' || p.peek() == '"') {
		quote := p.peek()
		p.pos++
		var b strings.Builder
		for {
			if p.eof() {
				return "", p.fail(string(quote))
			}
			r := p.peek()
			p.pos++
			if r == quote {
				return b.String(), nil
			}
			if r == '\\' && !p.eof() && (p.peek() == quote || p.peek() == '\\') {
				r = p.peek()
				p.pos++
			}
			b.WriteRune(r)
		}
	}
	var b strings.Builder
	for !p.eof() {
		r := p.peek()
		if r == '\\' && p.pos+1 < len(p.in) && p.in[p.pos+1] == ',' {
			b.WriteRune(',')
			p.pos += 2
			continue
		}
		if r == ',' || (closer != 0 && r == closer) {
			break
		}
		b.WriteRune(r)
		p.pos++
	}
	return strings.TrimRight(b.String(), " \t\r\n"), nil
}
