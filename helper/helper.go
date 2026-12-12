// Package helper launches the program's own executable as a helper with administrator privileges and waits for it to connect back:
// the side of the process that launches it, of what elevate.Launch and package connect do together.
//
// Start launches the executable as a subcommand, with the Args of a connect.Listener ahead of the helper's own arguments, behind the system's administrator prompt;
// the helper, dispatched on the subcommand, hands the arguments past it to connect.Dial. Start returns once the helper connected, with a Helper that holds the connection
// and learns when the helper exits.
package helper

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wzshiming/elevate"
	"github.com/wzshiming/elevate/connect"
)

// DefaultConnectTimeout is how long Start waits for the helper to connect back when Launcher.ConnectTimeout is 0, the prompt included.
const DefaultConnectTimeout = 5 * time.Minute

// exitGrace is how long the connection of a helper that exited already may take to be accepted: one quick to finish may connect, say what it has to and exit before its connection is taken.
var exitGrace = 250 * time.Millisecond

// ErrExited is the error of Start for a helper that exited with code 0 without connecting back.
var ErrExited = errors.New("helper: exited before connecting back")

// Launcher starts helpers; the zero value launches this process's executable with elevate.Launch.
type Launcher struct {
	// Launch starts the helper behind the administrator prompt; nil is elevate.Launch.
	Launch func(ctx context.Context, exe string, args []string) (elevate.Proc, error)
	// Executable is the program launched; empty is this process's own executable, its symlinks resolved.
	Executable string
	// ConnectTimeout bounds the wait for the helper to connect back, the prompt included; 0 is DefaultConnectTimeout.
	ConnectTimeout time.Duration
}

// Start launches this process's executable as command with args, with administrator privileges, see Launcher.Start.
func Start(ctx context.Context, command string, args []string) (*Helper, error) {
	var l Launcher
	return l.Start(ctx, command, args)
}

// Start launches Executable as command with args, with administrator privileges the user is prompted for, and waits for it to connect back:
// the helper runs as Executable command <the Args of a connect.Listener> args..., and hands what follows command to connect.Dial.
//
// Until the helper connects, ctx ending ends the wait, and the launch with it, which ends the prompt where the system lets it; from then on the helper outlives ctx, until Helper.Stop or Helper.Kill.
// It returns elevate.ErrDenied when the user declined the prompt, an *elevate.ExitError for a helper that exited non-zero before connecting, ErrExited for one that exited with code 0,
// ctx.Err() once ctx ended, and any other error of Launch or of the wait. command and args may hold no control characters: the launchers of some systems hand them to a shell.
func (l *Launcher) Start(ctx context.Context, command string, args []string) (*Helper, error) {
	exe := l.Executable
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err == nil {
			exe, err = filepath.EvalSymlinks(exe)
		}
		if err != nil {
			return nil, fmt.Errorf("helper: %w", err)
		}
	}
	for _, s := range slices.Concat([]string{exe, command}, args) {
		if strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return nil, fmt.Errorf("helper: control character in %q", s)
		}
	}
	launch := l.Launch
	if launch == nil {
		launch = func(ctx context.Context, exe string, args []string) (elevate.Proc, error) {
			return elevate.Launch(ctx, exe, args)
		}
	}
	timeout := l.ConnectTimeout
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}

	ln, err := connect.Listen()
	if err != nil {
		return nil, fmt.Errorf("helper: %w", err)
	}
	defer func() { _ = ln.Close() }()

	// The launch outlives ctx once the helper connected: Wait has to report how the helper really ended.
	lctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	h := &Helper{done: make(chan struct{}), cancel: cancel}
	// Launch may block on the prompt, as on Windows, so it runs aside and ctx ends the wait without it.
	launched := make(chan error, 1)
	go func() {
		proc, err := launch(lctx, exe, slices.Concat([]string{command}, ln.Args(), args))
		launched <- err
		if err == nil {
			err = proc.Wait()
		}
		h.err = err
		close(h.done)
	}()

	found, stop := make(chan net.Conn), make(chan struct{})
	defer close(stop)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case found <- conn:
			case <-stop:
				_ = conn.Close()
			}
		}
	}()

	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case h.conn = <-found:
			return h, nil
		case err := <-launched:
			if err != nil {
				cancel()
				return nil, err
			}
			launched = nil
		case <-h.done:
			select {
			case h.conn = <-found:
				return h, nil
			case <-time.After(exitGrace):
			}
			cancel()
			if h.err == nil {
				return nil, ErrExited
			}
			return nil, h.err
		case <-ctx.Done():
			cancel()
			return nil, ctx.Err()
		case <-deadline.C:
			cancel()
			return nil, fmt.Errorf("helper: did not connect back within %s", timeout)
		}
	}
}

// Helper is a launched helper that connected back.
type Helper struct {
	conn   net.Conn
	done   chan struct{}
	err    error
	cancel context.CancelFunc
	stop   sync.Once
}

// Conn returns the connection of the helper, a *net.UnixConn, which can pass file descriptors on Unix; the caller closes it once it read what it wants of it.
func (h *Helper) Conn() net.Conn { return h.conn }

// Done is closed once the helper exited, or its launcher did: the launcher of some systems exits before the helper, when a signal reaches both.
func (h *Helper) Done() <-chan struct{} { return h.done }

// Err returns how the helper ended once Done is closed: nil for exit code 0, an *elevate.ExitError for another, or another error of elevate.Proc.Wait.
func (h *Helper) Err() error {
	select {
	case <-h.done:
		return h.err
	default:
		return nil
	}
}

// Stop tells the helper to stop, closing the side of Conn this process writes to, which the helper reads as the end of its input, as it would if this process died,
// and waits for it to exit, for timeout at most; Conn stays open for what the helper says as it stops.
// It returns Err once the helper exited, and an error once timeout passed. It ends the launch either way.
func (h *Helper) Stop(timeout time.Duration) error {
	h.stop.Do(func() {
		if half, ok := h.conn.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		} else {
			_ = h.conn.Close()
		}
	})
	defer h.cancel()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-h.done:
		return h.err
	case <-timer.C:
		return fmt.Errorf("helper: did not exit within %s of being told to stop", timeout)
	}
}

// Kill closes Conn, ends the launch and waits for the launcher to return: for a helper that failed its caller.
func (h *Helper) Kill() {
	_ = h.conn.Close()
	h.cancel()
	<-h.done
}
