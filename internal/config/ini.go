package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// File is an INI file in the dialect of the AWS CLI configuration files:
// "[section]" headers, "key = value" settings, "#" or ";" comment lines and
// indented lines that continue the previous setting.
//
// Edits are made line by line so that comments, blank lines, ordering and
// settings this program knows nothing about survive a round trip.
type File struct {
	Path   string
	lines  []string
	exists bool
}

// LoadFile reads path. A missing file is not an error: it yields an empty
// File that is created on Save.
func LoadFile(path string) (*File, error) {
	f := &File{Path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	f.exists = true
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		f.lines = append(f.lines, strings.TrimRight(sc.Text(), "\r"))
	}
	return f, sc.Err()
}

// Exists reports whether the file was present on disk when loaded.
func (f *File) Exists() bool { return f.exists }

func sectionHeader(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "[") {
		return "", false
	}
	end := strings.Index(t, "]")
	if end < 0 {
		return "", false
	}
	return strings.TrimSpace(t[1:end]), true
}

// keyValue splits a top-level "key = value" line. Indented lines belong to
// the setting above them and are not settings of their own.
func keyValue(line string) (key, value string, ok bool) {
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' || line[0] == ';' {
		return "", "", false
	}
	k, v, found := strings.Cut(line, "=")
	if !found {
		return "", "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}

// Sections returns the section names in file order, without duplicates.
func (f *File) Sections() []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range f.lines {
		if name, ok := sectionHeader(line); ok && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// HasSection reports whether the section exists.
func (f *File) HasSection(section string) bool {
	for _, s := range f.Sections() {
		if s == section {
			return true
		}
	}
	return false
}

// Get returns the value of key in section. When a section or a key appears
// several times the last occurrence wins, as it does for the AWS CLI.
func (f *File) Get(section, key string) (string, bool) {
	var (
		current string
		value   string
		found   bool
	)
	for _, line := range f.lines {
		if name, ok := sectionHeader(line); ok {
			current = name
			continue
		}
		if current != section {
			continue
		}
		if k, v, ok := keyValue(line); ok && k == key {
			value, found = v, true
		}
	}
	return value, found
}

// Set writes key = value in section, replacing the existing setting in place
// or appending it to the section, which is created when missing.
func (f *File) Set(section, key, value string) {
	if strings.ContainsAny(value, "\r\n") {
		value = strings.NewReplacer("\r", "", "\n", "").Replace(value)
	}
	setting := key + " = " + value
	var (
		current    string
		inSection  bool
		keyLine    = -1
		sectionEnd = -1 // index after the last non-blank line of the section
	)
	for i, line := range f.lines {
		if name, ok := sectionHeader(line); ok {
			current = name
			if name == section {
				inSection = true
				sectionEnd = i + 1
			}
			continue
		}
		if current != section {
			continue
		}
		if strings.TrimSpace(line) != "" {
			sectionEnd = i + 1
		}
		if k, _, ok := keyValue(line); ok && k == key {
			keyLine = i
		}
	}

	switch {
	case keyLine >= 0:
		// Drop the indented continuation lines of the value being replaced.
		end := keyLine + 1
		for end < len(f.lines) && f.lines[end] != "" && (f.lines[end][0] == ' ' || f.lines[end][0] == '\t') {
			end++
		}
		f.lines = append(f.lines[:keyLine], append([]string{setting}, f.lines[end:]...)...)
	case inSection:
		f.lines = append(f.lines[:sectionEnd], append([]string{setting}, f.lines[sectionEnd:]...)...)
	default:
		if n := len(f.lines); n > 0 && strings.TrimSpace(f.lines[n-1]) != "" {
			f.lines = append(f.lines, "")
		}
		f.lines = append(f.lines, "["+section+"]", setting)
	}
}

// Save writes the file atomically. New files, and the directory holding them,
// are private to the user; an existing file keeps its permissions.
func (f *File) Save() error {
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	mode := fs.FileMode(0o600)
	target := f.Path
	if resolved, err := filepath.EvalSymlinks(f.Path); err == nil {
		target = resolved // keep a symlinked configuration file a symlink
	}
	if st, err := os.Stat(target); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".hikube-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	content := strings.Join(f.lines, "\n")
	if content != "" {
		content += "\n"
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return fmt.Errorf("write %s: %w", f.Path, err)
	}
	f.exists = true
	return nil
}
