//go:build darwin || freebsd || linux

package broker

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// Listen opens the socket at path that Serve answers on, replacing a socket left there, and lets every user connect:
// Serve tells by their user ID whom it serves. The directory of path has to belong to the user the Server runs as and be
// writable by nobody else, so that nobody else can replace the socket.
func (s *Server) Listen(path string) (net.Listener, error) {
	if err := checkOwned(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode().Type() != fs.ModeSocket {
			return nil, fmt.Errorf("broker: %s exists and is not a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("broker: %w", err)
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("broker: %w", err)
	}
	return ln, nil
}

// checkOwned fails unless the directory at path belongs to the user this process runs as and nobody else can write to it.
func checkOwned(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("broker: %w", err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("broker: cannot tell who owns %s", path)
	}
	if int(st.Uid) != os.Geteuid() {
		return fmt.Errorf("broker: %s belongs to user %d, not to the user %d the service runs as", path, st.Uid, os.Geteuid())
	}
	if info.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("broker: %s can be written by others than its owner (mode %v)", path, info.Mode().Perm())
	}
	return nil
}

// peerUser returns the user ID, in decimal, of the process at the other end of conn.
func peerUser(conn net.Conn) (string, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return "", errors.New("not a Unix socket")
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return "", err
	}
	var uid uint32
	var credErr error
	if err := rc.Control(func(fd uintptr) { uid, credErr = peerUID(int(fd)) }); err != nil {
		return "", err
	}
	if credErr != nil {
		return "", credErr
	}
	return strconv.FormatUint(uint64(uid), 10), nil
}
