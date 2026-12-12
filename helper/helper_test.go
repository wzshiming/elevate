package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wzshiming/elevate"
	"github.com/wzshiming/elevate/connect"
)

// testProc is a launched helper that exits with err once done closes.
type testProc struct {
	done chan struct{}
	err  error
}

func (p *testProc) Wait() error {
	<-p.done
	return p.err
}

// testLauncher returns a Launcher that runs, in place of a process behind a prompt, child in this process with the connection to its parent and its own arguments,
// and has it exit with what child returns; it records the arguments of each launch on launches.
func testLauncher(child func(ctx context.Context, conn net.Conn, args []string) error) (*Launcher, <-chan []string) {
	launches := make(chan []string, 4)
	return &Launcher{
		Executable: "/x/app",
		Launch: func(ctx context.Context, exe string, args []string) (elevate.Proc, error) {
			launches <- slices.Concat([]string{exe}, args)
			proc := &testProc{done: make(chan struct{})}
			go func() {
				defer close(proc.done)
				conn, rest, err := connect.Dial(context.Background(), args[1:])
				if err != nil {
					proc.err = &elevate.ExitError{Code: 2, Stderr: err.Error()}
					return
				}
				defer func() { _ = conn.Close() }()
				proc.err = child(ctx, conn, rest)
			}()
			return proc, nil
		},
	}, launches
}

// exited is a Launch whose helper exits with err without connecting.
func exited(err error) func(context.Context, string, []string) (elevate.Proc, error) {
	return func(context.Context, string, []string) (elevate.Proc, error) {
		proc := &testProc{done: make(chan struct{}), err: err}
		close(proc.done)
		return proc, nil
	}
}

func TestStartLaunchesTheCommandWithWhereToConnectAndItsArgs(t *testing.T) {
	l, launches := testLauncher(func(_ context.Context, conn net.Conn, args []string) error {
		_, _ = fmt.Fprintln(conn, strings.Join(args, ","))
		_, _ = io.Copy(io.Discard, conn)
		_, _ = fmt.Fprintln(conn, "stopped")
		return nil
	})
	h, err := l.Start(t.Context(), "sub", []string{"-a", "", "b"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	got := <-launches
	if len(got) != 6 || got[0] != "/x/app" || got[1] != "sub" || !slices.Equal(got[3:], []string{"-a", "", "b"}) {
		t.Errorf("launched %q, want /x/app sub <where> -a \"\" b", got)
	}
	if err := h.Stop(5 * time.Second); err != nil {
		t.Errorf("Stop = %v, want nil for a helper that exited 0", err)
	}
	out, _ := io.ReadAll(h.Conn())
	_ = h.Conn().Close()
	if want := "-a,,b\nstopped\n"; string(out) != want {
		t.Errorf("the helper said %q, want %q: what it says once told to stop too", out, want)
	}
	if err := h.Err(); err != nil {
		t.Errorf("Err = %v, want nil", err)
	}
}

func TestStartReportsHowAHelperThatDidNotConnectEnded(t *testing.T) {
	for _, tc := range []struct {
		exit error
		want func(error) bool
	}{
		{elevate.ErrDenied, func(err error) bool { return err == elevate.ErrDenied }},
		{&elevate.ExitError{Code: 7, Stderr: "boom"}, func(err error) bool {
			ee, ok := errors.AsType[*elevate.ExitError](err)
			return ok && ee.Code == 7
		}},
		{nil, func(err error) bool { return err == ErrExited }},
	} {
		l := &Launcher{Executable: "/x/app", Launch: exited(tc.exit)}
		if h, err := l.Start(t.Context(), "sub", nil); h != nil || !tc.want(err) {
			t.Errorf("Start for a helper that exited with %v = %v", tc.exit, err)
		}
	}
}

func TestStartTakesTheConnectionOfAHelperThatExitedQuickly(t *testing.T) {
	l, _ := testLauncher(func(_ context.Context, conn net.Conn, _ []string) error {
		_, _ = fmt.Fprintln(conn, "done")
		return &elevate.ExitError{Code: 3}
	})
	h, err := l.Start(t.Context(), "sub", nil)
	if err != nil {
		t.Fatalf("Start = %v for a helper that connected, said its piece and exited, want its Helper", err)
	}
	defer func() { _ = h.Conn().Close() }()
	<-h.Done()
	if ee, ok := errors.AsType[*elevate.ExitError](h.Err()); !ok || ee.Code != 3 {
		t.Errorf("Err = %v, want exit 3", h.Err())
	}
	if out, _ := io.ReadAll(h.Conn()); string(out) != "done\n" {
		t.Errorf("the helper said %q, want done", out)
	}
}

func TestStartReturnsTheErrorOfLaunch(t *testing.T) {
	boom := errors.New("no launcher")
	l := &Launcher{Executable: "/x/app", Launch: func(context.Context, string, []string) (elevate.Proc, error) { return nil, boom }}
	if _, err := l.Start(t.Context(), "sub", nil); err != boom {
		t.Errorf("Start = %v, want the error of Launch", err)
	}
}

func TestStartEndsTheLaunchWhenCtxEndsBeforeTheHelperConnects(t *testing.T) {
	launched := make(chan context.Context, 1)
	l := &Launcher{Executable: "/x/app", Launch: func(ctx context.Context, _ string, _ []string) (elevate.Proc, error) {
		proc := &testProc{done: make(chan struct{})}
		go func() {
			<-ctx.Done()
			proc.err = ctx.Err()
			close(proc.done)
		}()
		launched <- ctx
		return proc, nil
	}}
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := l.Start(ctx, "sub", nil)
		result <- err
	}()
	lctx := <-launched
	cancel()
	if err := <-result; err != context.Canceled {
		t.Errorf("Start = %v once ctx ended at the prompt, want context.Canceled", err)
	}
	select {
	case <-lctx.Done():
	case <-time.After(5 * time.Second):
		t.Error("the launch's ctx still lasts after Start returned, want the prompt ended with it")
	}
}

func TestStartGivesUpOnAHelperThatDoesNotConnect(t *testing.T) {
	l := &Launcher{Executable: "/x/app", ConnectTimeout: 50 * time.Millisecond, Launch: func(ctx context.Context, _ string, _ []string) (elevate.Proc, error) {
		proc := &testProc{done: make(chan struct{})}
		go func() {
			<-ctx.Done()
			close(proc.done)
		}()
		return proc, nil
	}}
	if _, err := l.Start(t.Context(), "sub", nil); err == nil || !strings.Contains(err.Error(), "did not connect back") {
		t.Errorf("Start = %v, want that the helper did not connect back", err)
	}
}

func TestStartRefusesAControlCharacter(t *testing.T) {
	l, launches := testLauncher(func(context.Context, net.Conn, []string) error { return nil })
	if _, err := l.Start(t.Context(), "sub", []string{"a\nb"}); err == nil || !strings.Contains(err.Error(), "control character") {
		t.Errorf("Start = %v for an argument holding a newline, want it refused", err)
	}
	if len(launches) != 0 {
		t.Error("Start launched a helper for an argument it refuses")
	}
}

func TestHelperOutlivesCtxOnceConnected(t *testing.T) {
	stopped := make(chan error, 1)
	l, _ := testLauncher(func(ctx context.Context, conn net.Conn, _ []string) error {
		_, _ = io.Copy(io.Discard, conn)
		// A launcher kills its helper once its ctx ends: it must last while the helper stops.
		time.Sleep(50 * time.Millisecond)
		stopped <- ctx.Err()
		return nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	h, err := l.Start(ctx, "sub", nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = h.Conn().Close() }()
	cancel()
	if err := h.Stop(5 * time.Second); err != nil {
		t.Errorf("Stop = %v, want nil", err)
	}
	if err := <-stopped; err != nil {
		t.Errorf("the launch's ctx ended with %v while the helper was stopping, want it to outlive Start's ctx", err)
	}
}

func TestStopGivesUpOnAHelperThatDoesNotExit(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	l, _ := testLauncher(func(context.Context, net.Conn, []string) error {
		<-hang
		return nil
	})
	h, err := l.Start(t.Context(), "sub", nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = h.Conn().Close() }()
	if err := h.Stop(50 * time.Millisecond); err == nil || !strings.Contains(err.Error(), "did not exit") {
		t.Errorf("Stop = %v for a helper that hangs, want that it did not exit", err)
	}
}

func TestKillEndsAHelper(t *testing.T) {
	l, _ := testLauncher(func(_ context.Context, conn net.Conn, _ []string) error {
		_, _ = io.Copy(io.Discard, conn)
		return nil
	})
	h, err := l.Start(t.Context(), "sub", nil)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	h.Kill()
	select {
	case <-h.Done():
	default:
		t.Error("Done is open after Kill returned")
	}
}
