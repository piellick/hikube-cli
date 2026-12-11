package version

import (
	"strings"
	"testing"
)

func TestVersionStrings(t *testing.T) {
	defer func(v, c string) { Version, Commit = v, c }(Version, Commit)

	Version, Commit = "v1.2.3", "abc1234"
	if got := String("v0.1.0"); !strings.HasPrefix(got, "hikube-cli/1.2.3 Go/") || !strings.HasSuffix(got, " api/v0.1.0 commit/abc1234") {
		t.Errorf("String = %q", got)
	}
	if got := UserAgent(); !strings.HasPrefix(got, "hikube-cli/1.2.3 (") {
		t.Errorf("UserAgent = %q", got)
	}

	// Only the "v" of a version number is dropped.
	for in, want := range map[string]string{"1.2.3": "1.2.3", "dev": "dev", "v": "v", "vnext": "vnext", "v0.0.0-2026": "0.0.0-2026"} {
		Version = in
		if got := number(); got != want {
			t.Errorf("number(%q) = %q, want %q", in, got, want)
		}
	}

	Version, Commit = "dev", ""
	if got := String(""); strings.Contains(got, "api/") || strings.Contains(got, "commit/") {
		t.Errorf("String without API version and commit = %q", got)
	}
}
