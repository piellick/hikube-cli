package client

import "os"

func writeEmpty(path string) error {
	return os.WriteFile(path, []byte("not a certificate\n"), 0o600)
}
