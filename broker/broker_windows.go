package broker

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sioAFUnixGetPeerPID is SIO_AF_UNIX_GETPEERPID, which x/sys/windows lacks: the ID of the process at the other end of a Unix socket.
const sioAFUnixGetPeerPID = 0x58000100

// Listen opens the socket at path that Serve answers on, replacing what is left there. It makes the directory of path
// and replaces its access list, protected from what it would inherit, with one that gives SYSTEM and the Administrators
// group full control and the Users only what they need to connect to the socket, so that they cannot replace it; the
// directory has to be where only administrators can make one, such as under Program Files.
func (s *Server) Listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	sddl := "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	for _, user := range s.Users {
		if _, err := windows.StringToSid(user); err != nil {
			return nil, fmt.Errorf("broker: the user %q is not a SID: %w", user, err)
		}
		// Enough to go through the directory, and to read and write the socket.
		sddl += "(A;;FX;;;" + user + ")(A;OIIO;FRFW;;;" + user + ")"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		return nil, fmt.Errorf("broker: restrict %s: %w", dir, err)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("broker: %w", err)
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("broker: %w", err)
	}
	return ln, nil
}

// checkOwned does nothing on windows, where who may write to the executable is up to the access list of its directory.
func checkOwned(string) error { return nil }

// peerUser returns the SID of the account of the process at the other end of conn.
func peerUser(conn net.Conn) (string, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return "", errors.New("not a Unix socket")
	}
	rc, err := uc.SyscallConn()
	if err != nil {
		return "", err
	}
	var pid uint32
	var ioErr error
	if err := rc.Control(func(fd uintptr) {
		var n uint32
		ioErr = windows.WSAIoctl(windows.Handle(fd), sioAFUnixGetPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	}); err != nil {
		return "", err
	}
	if ioErr != nil {
		return "", fmt.Errorf("SIO_AF_UNIX_GETPEERPID: %w", ioErr)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", fmt.Errorf("open process %d: %w", pid, err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return "", fmt.Errorf("open the token of process %d: %w", pid, err)
	}
	defer func() { _ = token.Close() }()
	user, err := token.GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}
