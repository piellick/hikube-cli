// Package version holds the build identity of the hikube binary.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Set at build time with -ldflags "-X ...".
var (
	Version = "dev"
	Commit  = ""
)

func init() {
	if Version != "dev" {
		return
	}
	// A binary installed with `go install module@version` carries its version
	// in the build information.
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		Version = info.Main.Version
	}
}

// number is the version without the "v" of a git tag: release builds and
// `go install` then print the same thing.
func number() string {
	if len(Version) > 1 && Version[0] == 'v' && Version[1] >= '0' && Version[1] <= '9' {
		return Version[1:]
	}
	return Version
}

// UserAgent identifies the CLI to the API.
func UserAgent() string {
	return fmt.Sprintf("hikube-cli/%s (%s; %s) %s", number(), runtime.GOOS, runtime.GOARCH, runtime.Version())
}

// String is the text printed by `hikube --version`.
func String(apiVersion string) string {
	s := fmt.Sprintf("hikube-cli/%s Go/%s %s/%s", number(), strings.TrimPrefix(runtime.Version(), "go"), runtime.GOOS, runtime.GOARCH)
	if apiVersion != "" {
		s += " api/" + apiVersion
	}
	if Commit != "" {
		s += " commit/" + Commit
	}
	return s
}
