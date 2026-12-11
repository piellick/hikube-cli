package output

import (
	"io"
	"sort"
	"strings"

	"github.com/piellick/hikube-cli/internal/ojson"
)

// writeText renders the tab-separated text format of the AWS CLI: one line
// per object, scalar values in the alphabetical order of their keys, nested
// objects on their own lines prefixed with the upper-cased name of their key.
// It is meant for grep, cut and awk.
func writeText(w io.Writer, v any) error {
	var b strings.Builder
	formatText(&b, v, "", nil)
	_, err := io.WriteString(w, b.String())
	return err
}

func formatText(b *strings.Builder, item any, identifier string, scalarKeys []string) {
	switch t := item.(type) {
	case *ojson.Map:
		textObject(b, t, identifier, scalarKeys)
	case []any:
		textList(b, t, identifier)
	default:
		b.WriteString(scalarText(item))
		b.WriteByte('\n')
	}
}

func textList(b *strings.Builder, list []any, identifier string) {
	if len(list) == 0 {
		return
	}
	nested, allScalars := false, true
	for _, el := range list {
		if _, ok := el.([]any); ok {
			nested = true
		}
		if !isScalar(el) {
			allScalars = false
		}
	}
	switch {
	case nested:
		for _, el := range list {
			formatText(b, el, identifier, nil)
		}
	case allScalars:
		fields := make([]string, 0, len(list)+1)
		if identifier != "" {
			fields = append(fields, strings.ToUpper(identifier))
		}
		for _, el := range list {
			fields = append(fields, scalarText(el))
		}
		b.WriteString(strings.Join(fields, "\t"))
		b.WriteByte('\n')
	default:
		// Objects: every line shows the same columns, the union of the
		// scalar keys found in the list.
		keys := allScalarKeys(list)
		for _, el := range list {
			if !isScalar(el) {
				formatText(b, el, identifier, keys)
			}
		}
	}
}

func textObject(b *strings.Builder, m *ojson.Map, identifier string, scalarKeys []string) {
	var (
		scalars    []string
		nonScalars []string
	)
	if scalarKeys == nil {
		for _, key := range m.SortedKeys() {
			v, _ := m.Get(key)
			if isScalar(v) {
				scalars = append(scalars, scalarText(v))
			} else {
				nonScalars = append(nonScalars, key)
			}
		}
	} else {
		inColumns := map[string]bool{}
		for _, key := range scalarKeys {
			inColumns[key] = true
			if v, ok := m.Get(key); ok {
				scalars = append(scalars, scalarText(v))
			} else {
				scalars = append(scalars, "")
			}
		}
		for _, key := range m.SortedKeys() {
			if !inColumns[key] {
				nonScalars = append(nonScalars, key)
			}
		}
	}
	if len(scalars) > 0 {
		if identifier != "" {
			scalars = append([]string{strings.ToUpper(identifier)}, scalars...)
		}
		b.WriteString(strings.Join(scalars, "\t"))
		b.WriteByte('\n')
	}
	for _, key := range nonScalars {
		v, _ := m.Get(key)
		formatText(b, v, key, nil)
	}
}

// allScalarKeys returns the sorted union of the keys holding scalars in a
// list of objects.
func allScalarKeys(list []any) []string {
	seen := map[string]bool{}
	for _, el := range list {
		m, ok := el.(*ojson.Map)
		if !ok {
			continue
		}
		for _, key := range m.Keys() {
			if v, _ := m.Get(key); isScalar(v) {
				seen[key] = true
			}
		}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
