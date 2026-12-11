package output

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/piellick/hikube-cli/internal/ojson"
)

// The table format follows the AWS CLI: a title per nested level, the scalar
// members of an object as a header row and a value row, lists of objects as
// one row per object, and nested objects as indented sub-tables.
//
//	-------------------------------------
//	|           ListInstances           |
//	+-----------------------------------+
//	||            instances            ||
//	|+----------+-----------+----------+|
//	||   name   |  status   | running  ||
//	|+----------+-----------+----------+|
//	||  web-1   |  ready    |  True    ||
//	|+----------+-----------+----------+|

const cellPadding = 2

type tableSection struct {
	title   string
	hasHead bool
	headers []string
	rows    [][]string
	indent  int
}

type tableBuilder struct {
	sections []*tableSection
}

func (t *tableBuilder) current() *tableSection {
	if len(t.sections) == 0 {
		t.sections = append(t.sections, &tableSection{})
	}
	return t.sections[len(t.sections)-1]
}

func (t *tableBuilder) newSection(title string, indent int) {
	t.sections = append(t.sections, &tableSection{title: title, indent: indent})
}

func (t *tableBuilder) addHeader(headers []string) {
	s := t.current()
	s.hasHead = true
	s.headers = headers
}

func (t *tableBuilder) addRow(row []string) {
	s := t.current()
	width := len(s.headers)
	if width == 0 && len(s.rows) > 0 {
		width = len(s.rows[0])
	}
	if width != 0 && len(row) != width {
		// A row of another shape starts an untitled section of its own.
		t.sections = append(t.sections, &tableSection{indent: s.indent})
		s = t.current()
	}
	s.rows = append(s.rows, row)
}

func writeTable(w io.Writer, title string, v any) error {
	t := &tableBuilder{}
	if isScalar(v) {
		t.newSection(title, 0)
		t.addRow([]string{scalarText(v)})
	} else {
		t.build(title, v, 0)
	}
	_, err := io.WriteString(w, t.render())
	return err
}

func (t *tableBuilder) build(title string, current any, indent int) {
	switch c := current.(type) {
	case []any:
		if len(c) == 0 {
			return
		}
		t.newSection(title, indent)
		if _, ok := c[0].(*ojson.Map); ok {
			t.listOfObjects(title, c, indent)
			return
		}
		for _, item := range c {
			switch it := item.(type) {
			case []any:
				allScalars := true
				for _, el := range it {
					allScalars = allScalars && isScalar(el)
				}
				if allScalars {
					row := make([]string, len(it))
					for i, el := range it {
						row[i] = scalarText(el)
					}
					t.addRow(row)
				} else {
					t.build("", it, indent)
				}
			case *ojson.Map:
				t.object(it, indent)
			default:
				t.addRow([]string{scalarText(item)})
			}
		}
	case *ojson.Map:
		if c.Len() == 0 {
			return
		}
		t.newSection(title, indent)
		t.object(c, indent)
	}
}

func (t *tableBuilder) object(m *ojson.Map, indent int) {
	var headers, more []string
	for _, key := range m.SortedKeys() {
		if v, _ := m.Get(key); isScalar(v) {
			headers = append(headers, key)
		} else {
			more = append(more, key)
		}
	}
	switch {
	case len(headers) == 1:
		v, _ := m.Get(headers[0])
		t.addRow([]string{headers[0], scalarText(v)})
	case len(headers) > 1:
		t.addHeader(headers)
		row := make([]string, len(headers))
		for i, key := range headers {
			v, _ := m.Get(key)
			row[i] = scalarText(v)
		}
		t.addRow(row)
	}
	for _, key := range more {
		v, _ := m.Get(key)
		t.build(key, v, indent+1)
	}
}

func (t *tableBuilder) listOfObjects(title string, list []any, indent int) {
	headers := allScalarKeys(list)
	isHeader := map[string]bool{}
	for _, h := range headers {
		isHeader[h] = true
	}
	var more []string
	seen := map[string]bool{}
	for _, el := range list {
		if m, ok := el.(*ojson.Map); ok {
			for _, key := range m.SortedKeys() {
				if !isHeader[key] && !seen[key] {
					seen[key] = true
					more = append(more, key)
				}
			}
		}
	}
	if len(headers) > 0 {
		t.addHeader(headers)
	}
	first := true
	for _, el := range list {
		m, ok := el.(*ojson.Map)
		if !ok {
			continue
		}
		if !first && len(more) > 0 {
			t.newSection(title, indent)
			if len(headers) > 0 {
				t.addHeader(headers)
			}
		}
		first = false
		if len(headers) > 0 {
			row := make([]string, len(headers))
			for i, key := range headers {
				if v, ok := m.Get(key); ok {
					row[i] = scalarText(v)
				}
			}
			t.addRow(row)
		}
		for _, key := range more {
			if v, ok := m.Get(key); ok {
				t.build(key, v, indent+1)
			}
		}
	}
}

// columns returns the natural width of each column of a section.
func (s *tableSection) columns() []int {
	n := len(s.headers)
	for _, row := range s.rows {
		if len(row) > n {
			n = len(row)
		}
	}
	widths := make([]int, n)
	measure := func(cells []string) {
		for i, cell := range cells {
			if w := utf8.RuneCountInString(cell) + 2*cellPadding; w > widths[i] {
				widths[i] = w
			}
		}
	}
	measure(s.headers)
	for _, row := range s.rows {
		measure(row)
	}
	return widths
}

// inner returns the natural width between the borders of a section.
func inner(cols []int, title string) int {
	width := 0
	for _, c := range cols {
		width += c
	}
	if len(cols) > 1 {
		width += len(cols) - 1
	}
	if t := utf8.RuneCountInString(title) + 2*cellPadding; t > width {
		width = t
	}
	return width
}

func (t *tableBuilder) render() string {
	// Drop sections with nothing to show.
	var sections []*tableSection
	for _, s := range t.sections {
		if s.title != "" || len(s.rows) > 0 || len(s.headers) > 0 {
			sections = append(sections, s)
		}
	}
	if len(sections) == 0 {
		return ""
	}
	// Sections that repeat for each element of a list share their column
	// widths, so that the rows line up from one element to the next.
	natural := make([][]int, len(sections))
	shared := map[string][]int{}
	for i, s := range sections {
		natural[i] = s.columns()
		key := fmt.Sprintf("%d\x00%s\x00%s", s.indent, s.title, strings.Join(s.headers, "\x00"))
		if !s.hasHead {
			key = fmt.Sprintf("%d\x00%d", i, len(natural[i])) // nothing to line up with
		}
		widest, ok := shared[key]
		if !ok || len(widest) != len(natural[i]) {
			shared[key] = natural[i]
			continue
		}
		for c, w := range natural[i] {
			if w > widest[c] {
				widest[c] = w
			}
		}
		natural[i] = widest
	}
	total := 0
	for i, s := range sections {
		if w := inner(natural[i], s.title) + 2 + 2*s.indent; w > total {
			total = w
		}
	}

	var b strings.Builder
	b.WriteString(strings.Repeat("-", total))
	b.WriteByte('\n')
	for i, s := range sections {
		edge := strings.Repeat("|", s.indent)
		inner := total - 2 - 2*s.indent
		widths := stretch(natural[i], inner)
		line := func(content string) {
			b.WriteString(edge + content + edge + "\n")
		}
		separator := func() {
			if len(widths) == 0 {
				line("+" + strings.Repeat("-", inner) + "+")
				return
			}
			parts := make([]string, len(widths))
			for i, w := range widths {
				parts[i] = strings.Repeat("-", w)
			}
			line("+" + strings.Join(parts, "+") + "+")
		}
		if s.title != "" {
			line("|" + center(s.title, inner) + "|")
			separator()
		}
		if s.hasHead && len(s.headers) > 0 {
			cells := make([]string, len(widths))
			for i := range widths {
				cells[i] = center(cell(s.headers, i), widths[i])
			}
			line("|" + strings.Join(cells, "|") + "|")
			separator()
		}
		for _, row := range s.rows {
			cells := make([]string, len(widths))
			for i := range widths {
				cells[i] = left(cell(row, i), widths[i])
			}
			line("|" + strings.Join(cells, "|") + "|")
		}
		if len(s.rows) > 0 {
			separator()
		}
	}
	return b.String()
}

func cell(cells []string, i int) string {
	if i < len(cells) {
		return cells[i]
	}
	return ""
}

// stretch widens the columns evenly so that they fill the section.
func stretch(widths []int, inner int) []int {
	if len(widths) == 0 {
		return widths
	}
	used := len(widths) - 1
	for _, w := range widths {
		used += w
	}
	extra := inner - used
	out := append([]int(nil), widths...)
	for i := 0; extra > 0; i = (i + 1) % len(out) {
		out[i]++
		extra--
	}
	return out
}

func center(s string, width int) string {
	gap := width - utf8.RuneCountInString(s)
	if gap <= 0 {
		return s
	}
	leftGap := gap / 2
	return strings.Repeat(" ", leftGap) + s + strings.Repeat(" ", gap-leftGap)
}

func left(s string, width int) string {
	gap := width - utf8.RuneCountInString(s) - cellPadding
	if gap < 0 {
		gap = 0
	}
	return strings.Repeat(" ", cellPadding) + s + strings.Repeat(" ", gap)
}
