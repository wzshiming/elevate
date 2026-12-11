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

// Listener is where a helper started with elevate.Launch connects back to the process that launched it, with Dial.
//
// It is a Unix socket in a directory of its own that only this user and administrators can reach: on Unix a
// directory of mode 0700, which root reaches regardless; on Windows, which has Unix sockets from Windows 10
// 1803 and Windows Server 2019 on, a directory whose access list lets in this user, SYSTEM and the
// Administrators group alone, so that a helper running as another administrator, as UAC may start it, still
// gets in.
type Listener struct {
	ln   net.Listener
	path string
	dir  string

	found chan net.Conn
	done  chan struct{}
	once  sync.Once

	mu       sync.Mutex
	deadline *time.Timer
	expired  chan struct{}
}

// Listen opens a Listener.
func Listen() (*Listener, error) {
	dir, err := socketDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", path)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	l := &Listener{ln: ln, path: path, dir: dir, found: make(chan net.Conn), done: make(chan struct{}), expired: make(chan struct{})}
	go l.accept()
	return l, nil
}

// accept hands Accept each connection until the listener closes.
func (l *Listener) accept() {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			_ = l.Close()
			return
		}
		select {
		case l.found <- conn:
		case <-l.done:
			_ = conn.Close()
		}
	}
}

// Args returns the arguments that tell a helper where to connect: launch it with them, ahead of its own, and it hands them to Dial.
// Args holds no control character, which the launchers of some systems could not pass on.
func (l *Listener) Args() []string {
	return []string{l.path}
}

// Accept waits for the next helper to connect and returns its connection, a *net.UnixConn; on Unix, though not on Windows, it can pass file descriptors.
// It fails with net.ErrClosed once the Listener is closed, and with os.ErrDeadlineExceeded once the deadline of SetDeadline passes.
func (l *Listener) Accept() (net.Conn, error) {
	l.mu.Lock()
	expired := l.expired
	l.mu.Unlock()
	select {
	case conn := <-l.found:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	case <-expired:
		return nil, os.ErrDeadlineExceeded
	}
}

// SetDeadline sets when Accept stops waiting; the zero time waits for as long as the Listener is open.
func (l *Listener) SetDeadline(t time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.deadline != nil {
		l.deadline.Stop()
		l.deadline = nil
	}
	// A timer that fires as it is stopped closes the channel of its own deadline, never that of this one.
	l.expired = make(chan struct{})
	if t.IsZero() {
		return nil
	}
	expired := l.expired
	l.deadline = time.AfterFunc(time.Until(t), func() { close(expired) })
	return nil
}

// Addr returns the address of the socket the Listener listens on.
func (l *Listener) Addr() net.Addr {
	return l.ln.Addr()
}

// Close stops the Listener, closing the connections it took but Accept did not return, and removes its socket.
func (l *Listener) Close() error {
	var err error
	l.once.Do(func() {
		close(l.done)
		err = l.ln.Close()
		_ = os.RemoveAll(l.dir)
	})
	return err
}

// ErrUsage reports that the arguments of a helper do not begin with the Args of a Listener.
var ErrUsage = errors.New("connect: the arguments do not begin with where to connect, the Args of a Listener")

// SplitArgs splits the arguments of a helper into where, the Args of the Listener they begin with, and rest, the helper's own, without connecting:
// a helper checks its own before it connects, or before it asks for anything, with it. It fails with ErrUsage when args do not begin with where.
func SplitArgs(args []string) (where, rest []string, err error) {
	if len(args) < 1 || !filepath.IsAbs(args[0]) {
		return nil, nil, ErrUsage
	}
	return args[:1], args[1:], nil
}

// Dial connects a helper to the process that launched it, at what args begin with, the Args of its Listener, and returns the rest of args, the helper's own.
// It fails with ErrUsage when args do not begin with them, and waits 5s at most to connect when ctx has no deadline.
func Dial(ctx context.Context, args []string) (conn net.Conn, rest []string, err error) {
	where, rest, err := SplitArgs(args)
	if err != nil {
		return nil, nil, err
	}
	var d net.Dialer
	if _, ok := ctx.Deadline(); !ok {
		d.Timeout = 5 * time.Second
	}
	conn, err = d.DialContext(ctx, "unix", where[0])
	if err != nil {
		return nil, nil, err
	}
	return conn, rest, nil
}
