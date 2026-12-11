package params

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

// LoadValue resolves the file:// and fileb:// prefixes: the value of the
// option is then the content of the named file, as with the AWS CLI.
func LoadValue(raw string) (string, error) {
	for _, prefix := range []string{"file://", "fileb://"} {
		if !strings.HasPrefix(raw, prefix) {
			continue
		}
		path := raw[len(prefix):]
		if path == "~" || strings.HasPrefix(path, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, strings.TrimPrefix(path, "~"))
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("Unable to load paramfile %s: %w", raw, err)
		}
		return string(data), nil
	}
	return raw, nil
}

// looksLikeJSON reports whether text starts like a JSON object or array.
func looksLikeJSON(text string, openers string) bool {
	t := strings.TrimLeft(text, " \t\r\n")
	return t != "" && strings.ContainsRune(openers, rune(t[0]))
}

func decodeJSON(text string) (any, error) {
	v, err := ojson.Decode([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("Invalid JSON: %w\nJSON received: %s", err, abbreviate(text))
	}
	return v, nil
}

func abbreviate(s string) string {
	const limit = 200
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}

// FromArgs converts the raw values given to one option into the value sent to
// the API. raw holds one entry per value: `--ssh-keys a b` gives two.
//
// Structures, maps and lists accept JSON as well as the shorthand syntax;
// JSON input is typed strictly, shorthand input leniently.
func FromArgs(s *apimodel.Schema, raw []string, validate bool, path string) (any, []string, error) {
	texts := make([]string, len(raw))
	for i, r := range raw {
		text, err := LoadValue(r)
		if err != nil {
			return nil, nil, err
		}
		texts[i] = text
	}
	if len(texts) == 0 {
		return nil, nil, fmt.Errorf("expected at least one value")
	}
	strict := &Coercer{Validate: validate}
	lenient := &Coercer{Validate: validate, Lenient: true}
	problems := func() []string { return append(strict.Problems(), lenient.Problems()...) }

	switch s.Kind() {
	case apimodel.KindList:
		if len(texts) == 1 && looksLikeJSON(texts[0], "[") {
			decoded, err := decodeJSON(texts[0])
			if err != nil {
				return nil, nil, err
			}
			v, err := strict.Coerce(s, decoded, path)
			return v, problems(), err
		}
		out := make([]any, len(texts))
		for i, text := range texts {
			v, err := element(s.Items, text, strict, lenient, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, nil, err
			}
			out[i] = v
		}
		return out, problems(), nil

	case apimodel.KindStructure, apimodel.KindMap:
		if len(texts) == 1 {
			v, err := element(s, texts[0], strict, lenient, path)
			return v, problems(), err
		}
		// Several values are merged: --tags a=1 b=2
		merged := ojson.NewMap()
		for _, text := range texts {
			v, err := element(s, text, strict, lenient, path)
			if err != nil {
				return nil, nil, err
			}
			m, ok := v.(*ojson.Map)
			if !ok {
				return nil, nil, &TypeError{Path: path, Value: v, Valid: s.TypeName()}
			}
			for _, k := range m.Keys() {
				x, _ := m.Get(k)
				merged.Set(k, x)
			}
		}
		return merged, problems(), nil
	}

	// Scalars and documents take a single value; the last one wins.
	v, err := element(s, texts[len(texts)-1], strict, lenient, path)
	return v, problems(), err
}

// element converts one command line value.
func element(s *apimodel.Schema, text string, strict, lenient *Coercer, path string) (any, error) {
	switch s.Kind() {
	case apimodel.KindStructure, apimodel.KindMap:
		if looksLikeJSON(text, "{") {
			decoded, err := decodeJSON(text)
			if err != nil {
				return nil, err
			}
			return strict.Coerce(s, decoded, path)
		}
		parsed, err := ParseShorthand(text)
		if err != nil {
			return nil, err
		}
		return lenient.Coerce(s, parsed, path)
	case apimodel.KindList:
		if looksLikeJSON(text, "[") {
			decoded, err := decodeJSON(text)
			if err != nil {
				return nil, err
			}
			return strict.Coerce(s, decoded, path)
		}
		return lenient.Coerce(s, text, path)
	case apimodel.KindDocument:
		if looksLikeJSON(text, "{[") {
			return decodeJSON(text)
		}
		if parsed, err := ParseShorthand(text); err == nil {
			return parsed, nil
		}
		return text, nil
	}
	return lenient.Coerce(s, text, path)
}
