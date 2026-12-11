// Package connect is where a helper started with elevate.Launch connects back to the process that launched it:
// Listen opens a Listener, elevate.Launch passes the helper the Listener's Args ahead of its own, and the
// helper hands its arguments to Dial.
package connect

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// maxSocketPath is about as many bytes as the path of a Unix socket can hold: 104 on BSD and macOS, 108 on Linux and Windows.
const maxSocketPath = 100

// Listener is where a helper started with elevate.Launch connects back to the process that launched it, with Dial.
// It is a net.Listener.
//
// It is a Unix socket in a directory of its own that only this user and administrators can reach: on Unix a
// directory of mode 0700, which root reaches regardless; on Windows, which has Unix sockets from Windows 10
// 1803 and Windows Server 2019 on, a directory whose access list lets in this user, SYSTEM and the
// Administrators group alone, so that a helper running as another administrator, as UAC may start it, still
// gets in.
type Listener struct {
	ln   *net.UnixListener
	path string
	dir  string
	once sync.Once
	err  error
}

var _ net.Listener = (*Listener)(nil)

// Listen opens a Listener.
func Listen() (*Listener, error) {
	dir, err := socketDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "s")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &Listener{ln: ln, path: path, dir: dir}, nil
}

// Args returns the arguments that tell a helper where to connect: launch it with them, ahead of its own, and it hands them to Dial.
// Args holds no control character, which the launchers of some systems could not pass on.
func (l *Listener) Args() []string {
	return []string{l.path}
}

// Accept waits for the next helper to connect and returns its connection, a *net.UnixConn; on Unix, though not on Windows, it can pass file descriptors.
// It fails with an error that is net.ErrClosed once the Listener is closed, and os.ErrDeadlineExceeded once the deadline of SetDeadline passes.
func (l *Listener) Accept() (net.Conn, error) {
	return l.ln.Accept()
}

// SetDeadline sets when Accept stops waiting; the zero time waits for as long as the Listener is open.
func (l *Listener) SetDeadline(t time.Time) error {
	return l.ln.SetDeadline(t)
}

// Addr returns the address of the socket the Listener listens on.
func (l *Listener) Addr() net.Addr {
	return l.ln.Addr()
}

// Close stops the Listener and removes its socket.
func (l *Listener) Close() error {
	l.once.Do(func() {
		l.err = l.ln.Close()
		_ = os.RemoveAll(l.dir)
	})
	return l.err
}

// ErrUsage reports that the arguments of a helper do not begin with the Args of a Listener.
var ErrUsage = errors.New("connect: the arguments do not begin with where to connect, the Args of a Listener")

// splitArgs splits the arguments of a helper into where to connect, the Args of the Listener they begin with, and the rest, the helper's own.
func splitArgs(args []string) (where string, rest []string, err error) {
	if len(args) < 1 || !filepath.IsAbs(args[0]) {
		return "", nil, ErrUsage
	}
	return args[0], args[1:], nil
}

// Dial connects a helper to the process that launched it, at what args begin with, the Args of its Listener, and returns the rest of args, the helper's own.
// It fails with ErrUsage when args do not begin with them, and waits 5s at most to connect when ctx has no deadline.
func Dial(ctx context.Context, args []string) (net.Conn, []string, error) {
	where, rest, err := splitArgs(args)
	if err != nil {
		return nil, nil, err
	}
	var d net.Dialer
	if _, ok := ctx.Deadline(); !ok {
		d.Timeout = 5 * time.Second
	}
	conn, err := d.DialContext(ctx, "unix", where)
	if err != nil {
		return nil, nil, err
	}
	return conn, rest, nil
}
