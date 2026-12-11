package params

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

// Coercer converts loosely typed input into the types of the API model and
// collects constraint violations along the way.
type Coercer struct {
	// Lenient accepts strings where the model wants numbers or booleans, and
	// a single value where it wants a list. It is set for values that come
	// from the shorthand syntax, where everything is a string.
	Lenient bool
	// Validate enables the checks of the constraints declared by the model
	// (enumerations, lengths, ranges, patterns).
	Validate bool

	problems []string
}

// Problems returns the constraint violations found so far.
func (c *Coercer) Problems() []string { return c.problems }

func (c *Coercer) problemf(format string, args ...any) {
	if c.Validate {
		c.problems = append(c.problems, fmt.Sprintf(format, args...))
	}
}

// TypeError is a value of the wrong JSON type for its parameter.
type TypeError struct {
	Path  string
	Value any
	Valid string
}

func (e *TypeError) Error() string {
	return fmt.Sprintf("Invalid type for parameter %s, value: %s, type: %s, valid types: %s",
		e.Path, display(e.Value), jsonType(e.Value), e.Valid)
}

func display(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := ojson.Marshal(v, "")
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func jsonType(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "list"
	case *ojson.Map:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

// Coerce checks v against the schema and returns the value to send. path
// names the parameter in error messages (disks[0].size).
func (c *Coercer) Coerce(s *apimodel.Schema, v any, path string) (any, error) {
	if v == nil {
		return nil, nil // an explicit JSON null is passed through
	}
	switch s.Kind() {
	case apimodel.KindStructure:
		m, ok := v.(*ojson.Map)
		if !ok {
			return nil, &TypeError{Path: path, Value: v, Valid: "structure"}
		}
		out := ojson.NewMap()
		for _, key := range m.Keys() {
			prop := s.Prop(key)
			if prop == nil {
				return nil, fmt.Errorf("Unknown parameter in %s: %q, must be one of: %s",
					path, key, strings.Join(s.PropNames(), ", "))
			}
			raw, _ := m.Get(key)
			val, err := c.Coerce(prop, raw, path+"."+key)
			if err != nil {
				return nil, err
			}
			out.Set(key, val)
		}
		for _, required := range s.Required {
			if !out.Has(required) {
				c.problemf("Missing required parameter in %s: %q", path, required)
			}
		}
		return out, nil

	case apimodel.KindMap:
		m, ok := v.(*ojson.Map)
		if !ok {
			return nil, &TypeError{Path: path, Value: v, Valid: "map"}
		}
		out := ojson.NewMap()
		for _, key := range m.Keys() {
			raw, _ := m.Get(key)
			val, err := c.Coerce(s.AdditionalProperties, raw, path+"."+key)
			if err != nil {
				return nil, err
			}
			out.Set(key, val)
		}
		return out, nil

	case apimodel.KindList:
		list, ok := v.([]any)
		if !ok {
			if !c.Lenient {
				return nil, &TypeError{Path: path, Value: v, Valid: "list"}
			}
			list = []any{v}
		}
		out := make([]any, len(list))
		for i, item := range list {
			val, err := c.Coerce(s.Items, item, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil

	case apimodel.KindString:
		return c.coerceString(s, v, path)
	case apimodel.KindInteger, apimodel.KindNumber:
		return c.coerceNumber(s, v, path)
	case apimodel.KindBoolean:
		switch t := v.(type) {
		case bool:
			return t, nil
		case string:
			if c.Lenient {
				switch strings.ToLower(t) {
				case "true":
					return true, nil
				case "false":
					return false, nil
				}
			}
		}
		return nil, &TypeError{Path: path, Value: v, Valid: "boolean"}
	}
	return v, nil // free-form document
}

func (c *Coercer) coerceString(s *apimodel.Schema, v any, path string) (any, error) {
	if s.IsInt64String() {
		// A 64-bit integer the API carries as a string.
		n, err := c.coerceNumber(&apimodel.Schema{Type: "integer", Format: s.Format, Minimum: s.Minimum, Maximum: s.Maximum}, v, path)
		if err != nil {
			return nil, err
		}
		return n.(json.Number).String(), nil
	}
	str, ok := v.(string)
	if !ok {
		return nil, &TypeError{Path: path, Value: v, Valid: "string"}
	}
	if len(s.Enum) > 0 && !contains(s.Enum, str) {
		c.problemf("Invalid value for parameter %s, value: %s, valid values: %s", path, str, enumList(s.Enum))
	}
	length := utf8.RuneCountInString(str)
	if s.MinLength != nil && length < *s.MinLength {
		c.problemf("Invalid length for parameter %s, value: %d, valid min length: %d", path, length, *s.MinLength)
	}
	if s.MaxLength != nil && length > *s.MaxLength {
		c.problemf("Invalid length for parameter %s, value: %d, valid max length: %d", path, length, *s.MaxLength)
	}
	if s.Pattern != "" && c.Validate {
		// Patterns Go cannot compile are left to the server.
		if re, err := regexp.Compile(s.Pattern); err == nil && !re.MatchString(str) {
			c.problemf("Invalid value for parameter %s, value: %s, must match the pattern: %s", path, str, s.Pattern)
		}
	}
	return str, nil
}

func (c *Coercer) coerceNumber(s *apimodel.Schema, v any, path string) (any, error) {
	valid := s.TypeName()
	var text string
	switch t := v.(type) {
	case json.Number:
		text = t.String()
	case string:
		if !c.Lenient {
			return nil, &TypeError{Path: path, Value: v, Valid: valid}
		}
		text = strings.TrimSpace(t)
	default:
		return nil, &TypeError{Path: path, Value: v, Valid: valid}
	}
	var f float64
	if s.Kind() == apimodel.KindInteger {
		if strings.HasPrefix(text, "-") || s.Format != "uint64" {
			i, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return nil, &TypeError{Path: path, Value: v, Valid: valid}
			}
			f = float64(i)
		} else {
			u, err := strconv.ParseUint(text, 10, 64)
			if err != nil {
				return nil, &TypeError{Path: path, Value: v, Valid: valid}
			}
			f = float64(u)
		}
	} else {
		parsed, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, &TypeError{Path: path, Value: v, Valid: valid}
		}
		f = parsed
	}
	if s.Minimum != nil && f < *s.Minimum {
		c.problemf("Invalid value for parameter %s, value: %s, valid min value: %s", path, text, formatBound(*s.Minimum))
	}
	if s.Maximum != nil && f > *s.Maximum {
		c.problemf("Invalid value for parameter %s, value: %s, valid max value: %s", path, text, formatBound(*s.Maximum))
	}
	return json.Number(text), nil
}

func formatBound(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func enumList(values []string) string {
	shown := make([]string, 0, len(values))
	for _, v := range values {
		if v == "" {
			continue // the "unset" member of protobuf enumerations
		}
		shown = append(shown, v)
	}
	return strings.Join(shown, ", ")
}

// ValidationError groups the constraint violations of one command.
type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "Parameter validation failed:\n" + strings.Join(e.Problems, "\n")
}
