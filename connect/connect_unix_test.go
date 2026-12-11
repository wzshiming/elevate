//go:build !windows

package connect

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSocketDirIsPrivate checks that the directory of a Listener's socket is reached by this user alone.
func TestSocketDirIsPrivate(t *testing.T) {
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if fi, err := os.Stat(filepath.Dir(l.Args()[0])); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("the directory of the socket is %v, %v; want it reached by this user alone", fi.Mode(), err)
	}
}
