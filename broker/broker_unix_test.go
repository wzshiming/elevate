//go:build darwin || freebsd || linux

package broker

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// otherUser is a user ID nobody runs the tests as.
const otherUser = "4294967294"

func currentUser(*testing.T) string { return strconv.Itoa(os.Getuid()) }

// socketDir makes a short directory for a socket, as a Unix socket path holds about 100 bytes at most.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "broker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestListenRefusesDirectoryOthersCanWrite(t *testing.T) {
	dir := socketDir(t)
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := server(t).Listen(filepath.Join(dir, "s")); err == nil {
		t.Fatal("Listen accepted a directory everybody can write to")
	}
}

func TestListenRefusesToReplaceFileThatIsNoSocket(t *testing.T) {
	path := filepath.Join(socketDir(t), "s")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := server(t).Listen(path); err == nil {
		t.Fatal("Listen replaced a regular file")
	}
}

func TestListenReplacesStaleSocketAndLetsEveryoneConnect(t *testing.T) {
	path := filepath.Join(socketDir(t), "s")
	s := server(t)
	ln, err := s.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	// A listener that dies without closing leaves its socket; make it so.
	if ul, ok := ln.(interface{ SetUnlinkOnClose(bool) }); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = ln.Close()
	ln, err = s.Listen(path)
	if err != nil {
		t.Fatalf("Listen over a stale socket: %v", err)
	}
	defer func() { _ = ln.Close() }()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o666 {
		t.Errorf("socket mode = %v, want 0666", info.Mode().Perm())
	}
}

func TestServeRunsExecutableOthersCanWrite(t *testing.T) {
	data, err := os.ReadFile(testExecutable(t))
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "exe")
	if err := os.WriteFile(exe, data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(exe, 0o777); err != nil {
		t.Fatal(err)
	}
	s := server(t)
	s.Executable = exe
	path := serve(t, s)
	marker := filepath.Join(t.TempDir(), "marker")
	p, err := Client{Path: path}.Launch(t.Context(), exe, []string{helperCommand, "touch", marker})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the helper did not run: %v", err)
	}
}
