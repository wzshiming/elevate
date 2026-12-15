//go:build darwin || freebsd || linux

package elevate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestIsElevatedMeansRoot(t *testing.T) {
	if got, want := IsElevated(), os.Geteuid() == 0; got != want {
		t.Errorf("IsElevated = %v, want %v", got, want)
	}
}

// ttRunSh starts sh -c script through start with the platform classifier and returns what Wait reports.
func ttRunSh(t *testing.T, script string) error {
	t.Helper()
	p, err := start(t.Context(), exec.CommandContext(t.Context(), "sh", "-c", script), classify)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return p.Wait()
}

func TestWaitReturnsNilOnExitZero(t *testing.T) {
	if err := ttRunSh(t, "exit 0"); err != nil {
		t.Errorf("Wait = %v, want nil", err)
	}
}

func TestWaitReportsExitCodeAndTrimmedStderr(t *testing.T) {
	var ee *ExitError
	err := ttRunSh(t, "echo boom >&2; exit 3")
	if want := (ExitError{3, "boom"}); !errors.As(err, &ee) || *ee != want {
		t.Errorf("Wait = %#v, want *ExitError %#v", err, want)
	}
}

func TestLaunchFailsWithoutPromptingWhenHelperIsMissing(t *testing.T) {
	p, err := Launch(t.Context(), filepath.Join(t.TempDir(), "missing"), nil)
	if p != nil || !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "elevate: ") {
		t.Errorf("Launch = %v, %v; want nil and a wrapped fs.ErrNotExist", p, err)
	}
}

func TestLaunchWithDoneCtxReturnsCtxErrBeforeLookingForHelper(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p, err := Launch(ctx, filepath.Join(t.TempDir(), "missing"), nil)
	if p != nil || err != context.Canceled {
		t.Errorf("Launch = %v, %v; want nil, context.Canceled", p, err)
	}
}

func TestWaitReportsLauncherKilledBySignalAsItsOwnError(t *testing.T) {
	err := ttRunSh(t, "kill -KILL $$")
	var ee *ExitError
	var killed *exec.ExitError
	if errors.As(err, &ee) || !errors.As(err, &killed) || killed.Exited() || !strings.HasPrefix(err.Error(), "elevate: wait for sh: ") {
		t.Errorf("Wait = %#v, want an error wrapping the signalled *exec.ExitError and no *ExitError", err)
	}
}

func TestStartFailureIsWrapped(t *testing.T) {
	p, err := start(t.Context(), exec.Command(filepath.Join(t.TempDir(), "missing")), classify)
	if p != nil || !errors.Is(err, fs.ErrNotExist) || !strings.HasPrefix(err.Error(), "elevate: ") {
		t.Errorf("start = %v, %v; want nil and a wrapped fs.ErrNotExist", p, err)
	}
}

func TestStartWithDoneCtxStartsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	marker := filepath.Join(t.TempDir(), "started")
	p, err := start(ctx, exec.Command("sh", "-c", "touch "+marker), classify)
	if p != nil || err != context.Canceled {
		t.Errorf("start = %v, %v; want nil, context.Canceled", p, err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Error("start ran the command although ctx was done")
	}
}

func TestWaitReturnsCtxErrPromptlyAndReapsLauncher(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// exec keeps sleep the killed process; dash would fork it as a grandchild holding stderr open.
	p, err := start(ctx, exec.CommandContext(ctx, "sh", "-c", "exec sleep 30"), classify)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	time.AfterFunc(100*time.Millisecond, cancel)
	begin := time.Now()
	err = p.Wait()
	if elapsed := time.Since(begin); elapsed > time.Second {
		t.Errorf("Wait took %v after cancel, want under 1s", elapsed)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Wait = %v, want context.Canceled", err)
	}
	// done closes once the launcher is reaped and nothing holds its stderr, so no sleep outlives it.
	select {
	case <-p.(*cmdProc).done:
	case <-time.After(2 * time.Second):
		t.Error("launcher not reaped or its stderr still held 2s after cancel")
	}
}

func TestWaitTwiceReturnsSameResult(t *testing.T) {
	p, err := start(t.Context(), exec.CommandContext(t.Context(), "sh", "-c", "exit 3"), classify)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	first := p.Wait()
	second := p.Wait()
	if first != second {
		t.Errorf("second Wait = %v, want the first result %v", second, first)
	}
	var ee *ExitError
	if !errors.As(second, &ee) || ee.Code != 3 {
		t.Errorf("second Wait = %#v, want *ExitError with Code 3", second)
	}
}

func TestWaitFromSeveralGoroutinesReturnsSameResult(t *testing.T) {
	p, err := start(t.Context(), exec.CommandContext(t.Context(), "sh", "-c", "exit 3"), classify)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	results := make([]error, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() { results[i] = p.Wait() })
	}
	wg.Wait()
	var ee *ExitError
	if !errors.As(results[0], &ee) || ee.Code != 3 {
		t.Fatalf("Wait = %#v, want *ExitError with Code 3", results[0])
	}
	for i, err := range results {
		if err != results[0] {
			t.Errorf("Wait %d = %v, want the same result as Wait 0, %v", i, err, results[0])
		}
	}
}

// A launcher that exits on its own just after ctx ended must not turn an already reported ctx.Err() into its exit code.
func TestWaitKeepsCtxErrWhenLauncherExitsLater(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p := &cmdProc{ctx: ctx, classify: classify, done: make(chan struct{})}
	if err := p.Wait(); err != context.Canceled {
		t.Fatalf("Wait = %v, want context.Canceled", err)
	}
	p.err = exec.Command("sh", "-c", "exit 3").Run()
	close(p.done)
	if err := p.Wait(); err != context.Canceled {
		t.Errorf("Wait after the launcher exited = %v, want the first result, context.Canceled", err)
	}
}

func TestWaitKeepsOnlyEndOfLongStderr(t *testing.T) {
	var ee *ExitError
	err := ttRunSh(t, "head -c 200000 /dev/zero | tr '\\0' x >&2; echo boom >&2; exit 3")
	if !errors.As(err, &ee) {
		t.Fatalf("Wait = %#v, want *ExitError", err)
	}
	// Trimming the final newline leaves one byte less than the limit.
	if ee.Code != 3 || len(ee.Stderr) != stderrLimit-1 || !strings.HasSuffix(ee.Stderr, "xboom") {
		t.Errorf("Wait = code %d, %d bytes of stderr ending %q; want code 3, %d bytes ending in boom", ee.Code, len(ee.Stderr), ee.Stderr[max(0, len(ee.Stderr)-8):], stderrLimit-1)
	}
}
