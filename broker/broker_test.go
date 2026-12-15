//go:build darwin || freebsd || linux || windows

package broker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/wzshiming/elevate"
)

// helperCommand, as the first argument of the test binary, makes it run as a helper instead of the tests.
const helperCommand = "broker-test-helper"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == helperCommand {
		os.Exit(helper(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// helper runs one command and returns the exit code:
//
//	exit <code> <stderr>    writes stderr to standard error and exits with code
//	touch <file>            creates file
//	sleep <duration> <file> sleeps for duration, then creates file
func helper(args []string) int {
	switch {
	case len(args) == 3 && args[0] == "exit":
		code, err := strconv.Atoi(args[1])
		if err != nil {
			return 2
		}
		fmt.Fprint(os.Stderr, args[2])
		return code
	case len(args) == 2 && args[0] == "touch":
		if err := os.WriteFile(args[1], nil, 0o644); err != nil {
			return 2
		}
		return 0
	case len(args) == 3 && args[0] == "sleep":
		d, err := time.ParseDuration(args[1])
		if err != nil {
			return 2
		}
		time.Sleep(d)
		if err := os.WriteFile(args[2], nil, 0o644); err != nil {
			return 2
		}
		return 0
	}
	return 2
}

// testExecutable is the test binary, which the Servers of the tests run.
func testExecutable(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// serve runs s on a socket of its own until the test ends and returns the socket's path.
func serve(t *testing.T, s *Server) string {
	t.Helper()
	dir := socketDir(t)
	path := filepath.Join(dir, "s")
	ln, err := s.Listen(path)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("Serve = %v, want context.Canceled", err)
		}
	})
	return path
}

// server is a Server of the test binary for the user running the tests.
func server(t *testing.T) *Server {
	return &Server{Executable: testExecutable(t), Commands: []string{helperCommand}, Users: []string{currentUser(t)}}
}

func TestLaunchRunsHelperAndReportsSuccess(t *testing.T) {
	path := serve(t, server(t))
	marker := filepath.Join(t.TempDir(), "marker")
	p, err := Client{Path: path}.Launch(t.Context(), testExecutable(t), []string{helperCommand, "touch", marker})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the helper did not run: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Errorf("second Wait = %v, want nil as the first", err)
	}
}

func TestLaunchReportsExitCodeAndStderr(t *testing.T) {
	path := serve(t, server(t))
	p, err := Client{Path: path}.Launch(t.Context(), testExecutable(t), []string{helperCommand, "exit", "3", "boom"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	var ee *elevate.ExitError
	if err := p.Wait(); !errors.As(err, &ee) || ee.Code != 3 || ee.Stderr != "boom" {
		t.Fatalf("Wait = %v, want an *elevate.ExitError with code 3 and stderr boom", err)
	}
}

func TestLaunchRefusesCommandNotAllowed(t *testing.T) {
	path := serve(t, server(t))
	_, err := Client{Path: path}.Launch(t.Context(), testExecutable(t), []string{"other", "exit", "0", ""})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("Launch = %v, want ErrRefused", err)
	}
}

func TestLaunchRefusesUserNotAllowed(t *testing.T) {
	s := server(t)
	s.Users = []string{otherUser}
	path := serve(t, s)
	_, err := Client{Path: path}.Launch(t.Context(), testExecutable(t), []string{helperCommand, "exit", "0", ""})
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("Launch = %v, want ErrRefused", err)
	}
}

func TestLaunchRefusesAnotherBuild(t *testing.T) {
	path := serve(t, server(t))
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, []byte("another build"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Client{Path: path}.Launch(t.Context(), other, []string{helperCommand, "exit", "0", ""})
	if !errors.Is(err, ErrMismatch) {
		t.Fatalf("Launch = %v, want ErrMismatch", err)
	}
}

func TestLaunchTakesPathAsGiven(t *testing.T) {
	path := serve(t, server(t))
	// No extension, and not executable: only a bare name is looked up as a program, the way elevate.Launch does.
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, []byte("another build"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Client{Path: path}.Launch(t.Context(), other, []string{helperCommand, "exit", "0", ""})
	if !errors.Is(err, ErrMismatch) {
		t.Fatalf("Launch = %v, want ErrMismatch", err)
	}
}

func TestLaunchWithoutServerFails(t *testing.T) {
	path := filepath.Join(socketDir(t), "s")
	_, err := Client{Path: path}.Launch(t.Context(), testExecutable(t), []string{helperCommand, "exit", "0", ""})
	if err == nil || errors.Is(err, ErrRefused) || errors.Is(err, ErrMismatch) {
		t.Fatalf("Launch = %v, want an error of the dial", err)
	}
}

func TestWaitReturnsContextErrorAndHelperOutlivesIt(t *testing.T) {
	path := serve(t, server(t))
	marker := filepath.Join(t.TempDir(), "marker")
	ctx, cancel := context.WithCancel(t.Context())
	p, err := Client{Path: path}.Launch(ctx, testExecutable(t), []string{helperCommand, "sleep", "500ms", marker})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	cancel()
	if err := p.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait = %v, want context.Canceled", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper did not outlive the context")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestLaunchWithDoneContextDoesNotDial(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := (Client{Path: "/nonexistent"}).Launch(ctx, testExecutable(t), nil); p != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Launch = %v, %v, want nil, context.Canceled", p, err)
	}
}

func TestFallbackStartsThroughServerBeforePrompt(t *testing.T) {
	path := serve(t, server(t))
	prompted := false
	prompt := func(ctx context.Context, exe string, args []string) (elevate.Proc, error) {
		prompted = true
		return nil, errors.New("prompt")
	}
	launch := elevate.Fallback(Client{Path: path}.Launch, prompt)
	marker := filepath.Join(t.TempDir(), "marker")
	p, err := launch(t.Context(), testExecutable(t), []string{helperCommand, "touch", marker})
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the helper did not run: %v", err)
	}
	if prompted {
		t.Error("the prompt was put up though the service started the helper")
	}
	// A command the service refuses falls back to the prompt.
	if _, err := launch(t.Context(), testExecutable(t), []string{"other"}); err == nil || err.Error() != "prompt" || !prompted {
		t.Errorf("launch of a refused command = %v, prompted %v; want the prompt's error", err, prompted)
	}
}

func TestServeRefusesRelativeExecutable(t *testing.T) {
	s := server(t)
	s.Executable = "relative"
	if err := s.Serve(t.Context(), nil); err == nil {
		t.Fatal("Serve accepted a relative executable")
	}
}
