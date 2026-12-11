package output

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// DefaultPager is used when no pager is configured, as in the AWS CLI v2.
func DefaultPager() string {
	if runtime.GOOS == "windows" {
		return "more"
	}
	return "less"
}

// Page sends content through the pager command when stdout is a terminal,
// and writes it directly otherwise. An empty pager disables paging.
//
// When the pager is less and the LESS variable is not set, it runs with
// LESS=FRX: output that fits on one screen is printed as if there were no
// pager at all.
func Page(stdout io.Writer, content []byte, pager string, isTerminal bool) error {
	if pager == "" || !isTerminal || len(content) == 0 {
		_, err := stdout.Write(content)
		return err
	}
	fields := strings.Fields(pager)
	path, err := exec.LookPath(fields[0])
	if err != nil {
		_, err := stdout.Write(content)
		return err
	}
	cmd := exec.Command(path, fields[1:]...) //nolint:gosec // the pager is chosen by the user
	cmd.Stdin = strings.NewReader(string(content))
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if _, set := os.LookupEnv("LESS"); !set {
		cmd.Env = append(cmd.Env, "LESS=FRX")
	}
	if err := cmd.Run(); err != nil {
		// A pager that cannot run must not lose the output.
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			_, werr := stdout.Write(content)
			return werr
		}
	}
	return nil
}
