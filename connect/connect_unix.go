//go:build !windows

package connect

import "os"

// socketDir makes a new directory for the socket of a Listener that only this user, and root, can reach.
func socketDir() (string, error) {
	dir, err := os.MkdirTemp("", "elevate-")
	// The path of a Unix socket holds about a hundred bytes.
	if err == nil && len(dir+"/s") > 100 {
		_ = os.Remove(dir)
		dir, err = os.MkdirTemp("/tmp", "elevate-")
	}
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}
