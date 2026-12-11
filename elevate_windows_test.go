package elevate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestShellExecuteInfoRunsExeAsAdministrator(t *testing.T) {
	args := []string{"tun-helper", "127.0.0.1:1", "a b"}
	info, err := shellExecuteInfoFor(`C:\x y\app.exe`, args, options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := windows.UTF16PtrToString(info.verb); got != "runas" {
		t.Errorf("verb = %q, want runas", got)
	}
	if got := windows.UTF16PtrToString(info.file); got != `C:\x y\app.exe` {
		t.Errorf("file = %q, want the exe", got)
	}
	if got, want := windows.UTF16PtrToString(info.parameters), windows.ComposeCommandLine(args); got != want {
		t.Errorf("parameters = %q, want %q", got, want)
	}
	if info.fMask != seeMaskNoCloseProcess|seeMaskNoAsync|seeMaskFlagNoUI || info.show != windows.SW_HIDE {
		t.Errorf("fMask, show = %#x, %d, want a hidden process handle without UI", info.fMask, info.show)
	}
}

func TestShellExecuteInfoTakesOwnerWindowAndVisibilityFromOptions(t *testing.T) {
	info, err := shellExecuteInfoFor(`C:\x\app.exe`, nil, newOptions([]Option{WithParentWindow(0x1234), WithVisibleWindow(), WithPrompt("ignored")}))
	if err != nil {
		t.Fatal(err)
	}
	if info.hwnd != 0x1234 {
		t.Errorf("hwnd = %#x, want 0x1234", info.hwnd)
	}
	if info.show != windows.SW_SHOWNORMAL {
		t.Errorf("show = %d, want SW_SHOWNORMAL", info.show)
	}
}

func TestPickOwnerTakesOnlyTheCallersForegroundWindow(t *testing.T) {
	const self, other = 100, 200
	for _, tc := range []struct {
		name          string
		foreground    windows.HWND
		foregroundPID uint32
		console       windows.HWND
		want          windows.HWND
	}{
		{"own window in front", 7, self, 0, 7},
		{"own console in front", 7, other, 7, 7},
		{"another program in front", 7, other, 0, 0},
		{"another program in front of own console", 7, other, 8, 0},
		{"nothing in front", 0, 0, 0, 0},
		{"nothing in front and no console", 0, self, 0, 0},
		{"owner of the foreground window unknown", 7, 0, 8, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := pickOwner(tc.foreground, tc.foregroundPID, self, tc.console); got != tc.want {
				t.Errorf("pickOwner = %#x, want %#x", got, tc.want)
			}
		})
	}
}

func TestOwnerWindowIsNoneOrTheForegroundWindow(t *testing.T) {
	// Which it is depends on the desktop the test runs in; borrowing any other window would be wrong everywhere.
	if got := ownerWindow(); got != 0 && got != windows.GetForegroundWindow() {
		t.Errorf("ownerWindow = %#x, want 0 or the foreground window %#x", got, windows.GetForegroundWindow())
	}
}

func TestShellExecuteInfoIsOwnedByOwnerWindow(t *testing.T) {
	info, err := shellExecuteInfoFor(`C:\x\app.exe`, nil, options{})
	if err != nil {
		t.Fatal(err)
	}
	if want := ownerWindow(); info.hwnd != want {
		t.Errorf("hwnd = %#x, want ownerWindow's %#x", info.hwnd, want)
	}
}

func TestShellExecuteErrorMapsCancelledToDenied(t *testing.T) {
	if err := shellExecuteError(windows.ERROR_CANCELLED, 0); !errors.Is(err, ErrDenied) {
		t.Errorf("shellExecuteError(ERROR_CANCELLED) = %v, want ErrDenied", err)
	}
	if err := shellExecuteError(windows.ERROR_FILE_NOT_FOUND, 0); errors.Is(err, ErrDenied) || !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Errorf("shellExecuteError(ERROR_FILE_NOT_FOUND) = %v, want it wrapped and not ErrDenied", err)
	}
}

func TestShellExecuteErrorWithoutLastErrorNamesSEErrCode(t *testing.T) {
	const seErrAccessDenied = 5
	for _, lastErr := range []error{nil, windows.Errno(0)} {
		err := shellExecuteError(lastErr, seErrAccessDenied)
		if err == nil || !strings.Contains(err.Error(), "SE_ERR 5") {
			t.Errorf("shellExecuteError(%v, 5) = %v, want it to name SE_ERR 5", lastErr, err)
		}
	}
}

// startChild starts a non-elevated child and wraps a handle to it the way Launch wraps an elevated one.
func startChild(t *testing.T, ctx context.Context, name string, args ...string) Proc {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	return newWinProc(ctx, h)
}

func TestWinProcWaitReturnsExitErrorWithCode(t *testing.T) {
	p := startChild(t, context.Background(), os.Getenv("ComSpec"), "/c", "exit 3")
	var exitErr *ExitError
	if err := p.Wait(); !errors.As(err, &exitErr) || exitErr.Code != 3 || exitErr.Stderr != "" {
		t.Errorf("Wait = %v, want *ExitError{Code: 3}", err)
	}
}

func TestWinProcWaitReturnsNilOnExitZero(t *testing.T) {
	p := startChild(t, context.Background(), os.Getenv("ComSpec"), "/c", "exit 0")
	if err := p.Wait(); err != nil {
		t.Errorf("Wait = %v, want nil", err)
	}
}

func TestWinProcWaitTwiceReturnsSameResult(t *testing.T) {
	p := startChild(t, context.Background(), os.Getenv("ComSpec"), "/c", "exit 3")
	first := p.Wait()
	second := p.Wait()
	if first != second {
		t.Errorf("second Wait = %v, want the first result %v", second, first)
	}
	var exitErr *ExitError
	if !errors.As(second, &exitErr) || exitErr.Code != 3 {
		t.Errorf("second Wait = %v, want *ExitError{Code: 3}", second)
	}
}

func TestWinProcWaitReturnsCtxErrWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := startChild(t, ctx, "ping", "-n", "30", "127.0.0.1")
	cancelled := make(chan time.Time, 1)
	time.AfterFunc(200*time.Millisecond, func() {
		cancelled <- time.Now()
		cancel()
	})
	err := p.Wait()
	returned := time.Now()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait = %v, want context.Canceled", err)
	}
	if d := returned.Sub(<-cancelled); d > time.Second {
		t.Errorf("Wait returned %v after cancel, want within 1s", d)
	}
}

// ttPipe returns a pipe's two ends; reading r fails with ERROR_BROKEN_PIPE exactly when w, the only handle to the write end, is closed.
func ttPipe(t *testing.T) (r, w windows.Handle) {
	t.Helper()
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.CloseHandle(r) })
	return r, w
}

// ttClosed reports, once it is known, whether the write end of the pipe read through r was closed.
func ttClosed(r windows.Handle) <-chan error {
	closed := make(chan error, 1)
	go func() {
		var n uint32
		closed <- windows.ReadFile(r, make([]byte, 1), &n, nil)
	}()
	return closed
}

func TestWinProcDroppedWithoutWaitClosesHandle(t *testing.T) {
	r, w := ttPipe(t)
	closed := ttClosed(r)
	// The handle only has to be one whose closing can be observed; nothing waits on it as a process.
	newWinProc(context.Background(), w)
	deadline := time.After(10 * time.Second)
	for {
		runtime.GC()
		select {
		case err := <-closed:
			if !errors.Is(err, windows.ERROR_BROKEN_PIPE) {
				t.Errorf("read = %v, want ERROR_BROKEN_PIPE from the closed write end", err)
			}
			return
		case <-deadline:
			t.Fatal("handle still open 10s after its Proc was dropped")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestWinProcKeepsHandleOpenWhileReferenced(t *testing.T) {
	r, w := ttPipe(t)
	closed := ttClosed(r)
	p := newWinProc(context.Background(), w)
	for range 5 {
		runtime.GC()
	}
	select {
	case err := <-closed:
		t.Errorf("handle closed (read = %v) although its Proc is still referenced", err)
	case <-time.After(200 * time.Millisecond):
	}
	p.h.close()
	if err := <-closed; !errors.Is(err, windows.ERROR_BROKEN_PIPE) {
		t.Errorf("read after close = %v, want ERROR_BROKEN_PIPE", err)
	}
	runtime.KeepAlive(p)
}

func TestWinProcWaitReturnsShellFailure(t *testing.T) {
	p := &winProc{ctx: context.Background(), started: make(chan struct{}), startErr: shellExecuteError(windows.ERROR_CANCELLED, 0)}
	close(p.started)
	if err := p.Wait(); !errors.Is(err, ErrDenied) {
		t.Errorf("Wait = %v, want ErrDenied", err)
	}
}

func TestWinProcWaitReturnsCtxErrWhilePromptIsUpAndClosesHandleLater(t *testing.T) {
	r, w := ttPipe(t)
	closed := ttClosed(r)
	ctx, cancel := context.WithCancel(context.Background())
	p := &winProc{ctx: ctx, started: make(chan struct{})}
	time.AfterFunc(100*time.Millisecond, cancel)
	begin := time.Now()
	if err := p.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(begin); elapsed > time.Second {
		t.Errorf("Wait took %v, want it to return within 1s of the cancel", elapsed)
	}
	select {
	case err := <-closed:
		t.Fatalf("handle closed (read = %v) before the shell returned it", err)
	case <-time.After(100 * time.Millisecond):
	}

	// The user approves after all: the shell hands over a process nobody waits for.
	p.adopt(w)
	close(p.started)
	select {
	case err := <-closed:
		if !errors.Is(err, windows.ERROR_BROKEN_PIPE) {
			t.Errorf("read = %v, want ERROR_BROKEN_PIPE from the closed handle", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("handle of the abandoned process still open after 5s")
	}
	if err := p.Wait(); !errors.Is(err, context.Canceled) {
		t.Errorf("second Wait = %v, want the first result, context.Canceled", err)
	}
}

func TestLaunchElevatedReportsMissingFileFromWait(t *testing.T) {
	if !IsElevated() {
		t.Skip("needs an elevated token so that UAC does not prompt")
	}
	p, err := Launch(context.Background(), filepath.Join(t.TempDir(), "missing.exe"), nil)
	if err != nil {
		t.Fatalf("Launch = %v, want the failure reported by Wait", err)
	}
	if err := p.Wait(); !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		t.Errorf("Wait = %v, want it to wrap ERROR_FILE_NOT_FOUND", err)
	}
}

func TestLaunchWithDoneCtxReturnsCtxErr(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, err := Launch(ctx, os.Getenv("ComSpec"), nil)
	if !errors.Is(err, context.Canceled) || p != nil {
		t.Errorf("Launch = %v, %v, want nil, context.Canceled", p, err)
	}
}

func TestLaunchElevatedReturnsExitError(t *testing.T) {
	if !IsElevated() {
		t.Skip("needs an elevated token so that UAC does not prompt")
	}
	p, err := Launch(context.Background(), os.Getenv("ComSpec"), []string{"/c", "exit", "3"})
	if err != nil {
		t.Fatal(err)
	}
	var exitErr *ExitError
	if err := p.Wait(); !errors.As(err, &exitErr) || exitErr.Code != 3 {
		t.Errorf("Wait = %v, want *ExitError{Code: 3}", err)
	}
}
