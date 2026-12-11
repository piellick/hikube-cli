// Package output renders API responses the way the AWS CLI does: the json,
// yaml, text and table formats, JMESPath filtering with --query, and paging.
package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jmespath/go-jmespath"

	"github.com/piellick/hikube-cli/internal/apimodel"
	"github.com/piellick/hikube-cli/internal/ojson"
)

// Formats accepted by --output.
const (
	FormatJSON  = "json"
	FormatYAML  = "yaml"
	FormatText  = "text"
	FormatTable = "table"
)

// Formats lists the supported output formats.
func Formats() []string {
	return []string{FormatJSON, FormatYAML, FormatText, FormatTable}
}

// ValidFormat reports whether name is a supported output format.
func ValidFormat(name string) bool {
	for _, f := range Formats() {
		if f == name {
			return true
		}
	}
	return false
}

// Query is a compiled JMESPath expression.
type Query struct {
	expr *jmespath.JMESPath
}

// CompileQuery validates a --query expression before any request is sent.
func CompileQuery(expression string) (*Query, error) {
	expr, err := jmespath.Compile(expression)
	if err != nil {
		return nil, fmt.Errorf("Bad value for --query %s: %w", expression, err)
	}
	return &Query{expr: expr}, nil
}

// Apply runs the expression on a decoded response.
func (q *Query) Apply(v any) (any, error) {
	result, err := q.expr.Search(ojson.ToPlain(v))
	if err != nil {
		return nil, fmt.Errorf("--query failed: %w", err)
	}
	return ojson.FromPlain(result), nil
}

// Normalize converts the 64-bit integers that the API carries as JSON strings
// back into numbers, guided by the response schema, so that they print,
// sort and compare as numbers in every output format and in --query.
func Normalize(v any, s *apimodel.Schema) any {
	if s == nil {
		return v
	}
	switch t := v.(type) {
	case *ojson.Map:
		switch s.Kind() {
		case apimodel.KindStructure:
			for _, key := range t.Keys() {
				if prop := s.Prop(key); prop != nil {
					x, _ := t.Get(key)
					t.Set(key, Normalize(x, prop))
				}
			}
		case apimodel.KindMap:
			for _, key := range t.Keys() {
				x, _ := t.Get(key)
				t.Set(key, Normalize(x, s.AdditionalProperties))
			}
		}
		return t
	case []any:
		if s.Kind() == apimodel.KindList {
			for i, item := range t {
				t[i] = Normalize(item, s.Items)
			}
		}
		return t
	case string:
		integer := s.Kind() == apimodel.KindInteger || s.IsInt64String()
		if integer && isInteger(t) {
			return json.Number(t)
		}
	}
	return v
}

func isInteger(s string) bool {
	if s == "" || len(s) > 20 {
		return false
	}
	_, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		_, err = strconv.ParseUint(s, 10, 64)
	}
	return err == nil
}

// IsEmpty reports whether a response carries nothing to print. Like the AWS
// CLI, nothing is printed for an empty object (the response of most delete,
// start or stop operations).
func IsEmpty(v any) bool {
	m, ok := v.(*ojson.Map)
	return ok && m.Len() == 0
}

// Write renders v in the given format. title names the operation and is used
// by the table format.
func Write(w io.Writer, format, title string, v any) error {
	switch format {
	case FormatJSON, "":
		return writeJSON(w, v)
	case FormatYAML:
		return writeYAML(w, v)
	case FormatText:
		return writeText(w, v)
	case FormatTable:
		return writeTable(w, title, v)
	}
	return fmt.Errorf("Unknown output type: %s (choose from %s)", format, strings.Join(Formats(), ", "))
}

func writeJSON(w io.Writer, v any) error {
	data, err := ojson.Marshal(v, "    ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}

// scalarText renders a scalar the way the text and table formats print it.
func scalarText(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func isScalar(v any) bool {
	switch v.(type) {
	case *ojson.Map, []any:
		return false
	}
	return true
}
