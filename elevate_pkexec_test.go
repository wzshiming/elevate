//go:build freebsd || linux

package elevate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// ttPkexecPaths makes paths the only places pkexec is looked for until the test ends.
func ttPkexecPaths(t *testing.T, paths ...string) {
	t.Helper()
	old := pkexecPaths
	pkexecPaths = paths
	t.Cleanup(func() { pkexecPaths = old })
}

// ttFile creates an empty executable file called name in a new directory and returns its path.
func ttFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLaunchCmdRunsPkexec(t *testing.T) {
	pkexec := ttFile(t, "pkexec")
	ttPkexecPaths(t, pkexec)
	cmd, err := launchCmd(t.Context(), "/x/app", []string{"tun-helper", "/tmp/s"}, newOptions([]Option{WithPrompt("p"), WithParentWindow(1), WithVisibleWindow()}))
	want := []string{pkexec, "/x/app", "tun-helper", "/tmp/s"}
	if err != nil || !slices.Equal(cmd.Args, want) {
		t.Errorf("launchCmd = %v, %v; want args %q", cmd, err, want)
	}
}

func TestLaunchCmdPrefersEarlierPkexec(t *testing.T) {
	first, second := ttFile(t, "pkexec"), ttFile(t, "pkexec")
	ttPkexecPaths(t, first, second)
	if cmd, err := launchCmd(t.Context(), "/x/app", nil, options{}); err != nil || cmd.Path != first {
		t.Errorf("launchCmd = %v, %v; want it to run %s", cmd, err, first)
	}
}

func TestLaunchCmdFallsBackToLaterPkexec(t *testing.T) {
	second := ttFile(t, "pkexec")
	ttPkexecPaths(t, filepath.Join(t.TempDir(), "pkexec"), second)
	if cmd, err := launchCmd(t.Context(), "/x/app", nil, options{}); err != nil || cmd.Path != second {
		t.Errorf("launchCmd = %v, %v; want it to run %s", cmd, err, second)
	}
}

func TestLaunchWithoutPkexecIsUnsupported(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "pkexec")
	ttPkexecPaths(t, missing)
	p, err := Launch(t.Context(), "/bin/sh", nil)
	if p != nil || !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), missing) {
		t.Errorf("Launch = %v, %v; want nil and errors.ErrUnsupported naming %s", p, err, missing)
	}
}

func TestLaunchWithDoneCtxReturnsCtxErrBeforeLookingForPkexec(t *testing.T) {
	ttPkexecPaths(t, filepath.Join(t.TempDir(), "pkexec"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := Launch(ctx, "/x/app", nil); p != nil || err != context.Canceled {
		t.Errorf("Launch = %v, %v; want nil, context.Canceled", p, err)
	}
}

func TestWaitReportsPkexecDenialAsErrDenied(t *testing.T) {
	for _, script := range []string{
		"echo 'Error executing command as another user: Request dismissed' >&2; exit 126",
		"echo 'Error executing command as another user: Not authorized' >&2; echo >&2; echo 'This incident has been reported.' >&2; exit 127",
	} {
		if err := ttRunSh(t, script); !errors.Is(err, ErrDenied) {
			t.Errorf("Wait after %q = %v, want ErrDenied", script, err)
		}
	}
}

func TestWaitReportsHelperExit126Or127AsExitError(t *testing.T) {
	for _, code := range []int{126, 127} {
		var ee *ExitError
		err := ttRunSh(t, "echo boom >&2; exit "+strconv.Itoa(code))
		if want := (ExitError{code, "boom"}); !errors.As(err, &ee) || *ee != want {
			t.Errorf("Wait = %#v, want *ExitError %#v", err, want)
		}
	}
}

func TestWaitReportsOtherPkexecExitAsExitError(t *testing.T) {
	var ee *ExitError
	if err := ttRunSh(t, "exit 1"); !errors.As(err, &ee) || ee.Code != 1 {
		t.Errorf("Wait = %#v, want *ExitError with Code 1", err)
	}
}

func TestClassifyDismissedOrUnauthorizedIsDenied(t *testing.T) {
	for _, tc := range []struct {
		code   int
		stderr string
	}{
		{126, "Error executing command as another user: Request dismissed\n"},
		{127, "Error executing command as another user: Not authorized\n\nThis incident has been reported.\n"},
	} {
		if err := classify(tc.code, tc.stderr); !errors.Is(err, ErrDenied) {
			t.Errorf("classify(%d, %q) = %v, want ErrDenied", tc.code, tc.stderr, err)
		}
	}
}

func TestClassifyPkexecFailureThatIsNoDenialIsExitError(t *testing.T) {
	for _, stderr := range []string{
		"Error accessing /x/app: No such file or directory\n",
		"Cannot run program app: No such file or directory\n",
	} {
		var ee *ExitError
		err := classify(127, stderr)
		if want := (ExitError{127, strings.TrimSpace(stderr)}); !errors.As(err, &ee) || *ee != want {
			t.Errorf("classify(127, %q) = %#v, want *ExitError %#v", stderr, err, want)
		}
	}
}

// ttCannotPrompt is what pkexec 124 says, exiting 127, without the system bus, without an agent or a terminal, and without an agent under --disable-internal-agent.
var ttCannotPrompt = []string{
	"Error getting authority: Error initializing authority: Could not connect: No such file or directory\n",
	"Error creating textual authentication agent: Error opening current controlling terminal for the process (`/dev/tty'): No such device or address\n",
	"Error executing command as another user: No authentication agent found.\n",
}

func TestClassifyPkexecThatCannotPromptIsUnsupported(t *testing.T) {
	for _, stderr := range ttCannotPrompt {
		var ee *ExitError
		err := classify(127, stderr)
		if !errors.Is(err, errors.ErrUnsupported) || errors.Is(err, ErrDenied) || errors.As(err, &ee) || !strings.Contains(err.Error(), strings.TrimSpace(stderr)) {
			t.Errorf("classify(127, %q) = %#v, want an error wrapping only errors.ErrUnsupported and quoting pkexec", stderr, err)
		}
	}
}

func TestClassifyHelperSayingPkexecCannotPromptWithAnotherCodeIsExitError(t *testing.T) {
	for _, stderr := range ttCannotPrompt {
		var ee *ExitError
		err := classify(1, stderr)
		if want := (ExitError{1, strings.TrimSpace(stderr)}); !errors.As(err, &ee) || *ee != want {
			t.Errorf("classify(1, %q) = %#v, want *ExitError %#v", stderr, err, want)
		}
	}
}

func TestClassifyOtherExitReportsCodeAndTrimmedStderr(t *testing.T) {
	var ee *ExitError
	err := classify(1, "  tun-helper: create tun: operation not permitted\n")
	if want := (ExitError{1, "tun-helper: create tun: operation not permitted"}); !errors.As(err, &ee) || *ee != want {
		t.Errorf("classify = %#v, want *ExitError %#v", err, want)
	}
}

// pkexec checks that exe exists before it asks for authorization, so this never prompts.
func TestLaunchMissingHelperIsNotDenied(t *testing.T) {
	if _, err := os.Stat("/usr/bin/pkexec"); err != nil {
		t.Skip("needs /usr/bin/pkexec")
	}
	p, err := Launch(t.Context(), filepath.Join(t.TempDir(), "missing"), nil)
	if err == nil {
		err = p.Wait()
	}
	if err == nil || errors.Is(err, ErrDenied) {
		t.Errorf("Launch and Wait = %#v, want an error other than ErrDenied", err)
	}
}

// ttFakePkexec installs script as the only pkexec, so that Launch runs end to end without a prompt.
func ttFakePkexec(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pkexec")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ttPkexecPaths(t, path)
}

// ttGranted is a pkexec that authorizes at once and becomes the helper, as the real one does.
const ttGranted = `exec "$@"`

func TestLaunchReturnsNilWhenHelperExitsZero(t *testing.T) {
	ttFakePkexec(t, ttGranted)
	p, err := Launch(t.Context(), "/bin/sh", []string{"-c", "exit 0"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Errorf("Wait = %v, want nil", err)
	}
}

func TestLaunchPassesExeAndArgsToHelperUnchanged(t *testing.T) {
	ttFakePkexec(t, ttGranted)
	out := filepath.Join(t.TempDir(), "args")
	args := []string{"-c", `printf '%s\n' "$@" > "$0"`, out, "a b", `c"d`, "e'f", "$HOME"}
	p, err := Launch(t.Context(), "/bin/sh", args)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := p.Wait(); err != nil {
		t.Fatalf("Wait = %v, want nil", err)
	}
	got, err := os.ReadFile(out)
	if want := "a b\nc\"d\ne'f\n$HOME\n"; err != nil || string(got) != want {
		t.Errorf("helper saw args %q, %v; want %q", got, err, want)
	}
}

func TestLaunchReportsHelperExitCodeAndStderr(t *testing.T) {
	ttFakePkexec(t, ttGranted)
	p, err := Launch(t.Context(), "/bin/sh", []string{"-c", "echo out; echo boom >&2; exit 3"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	var ee *ExitError
	err = p.Wait()
	if want := (ExitError{3, "boom"}); !errors.As(err, &ee) || *ee != want {
		t.Errorf("Wait = %#v, want *ExitError %#v", err, want)
	}
}

func TestLaunchReportsDismissedPromptAsErrDenied(t *testing.T) {
	ttFakePkexec(t, "echo 'Error executing command as another user: Request dismissed' >&2; exit 126")
	marker := filepath.Join(t.TempDir(), "ran")
	p, err := Launch(t.Context(), "/bin/sh", []string{"-c", "touch " + marker})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := p.Wait(); !errors.Is(err, ErrDenied) {
		t.Errorf("Wait = %v, want ErrDenied", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the helper ran although the prompt was dismissed")
	}
}

func TestLaunchReportsPkexecWithoutAgentAsUnsupported(t *testing.T) {
	ttFakePkexec(t, "echo \"Error creating textual authentication agent: Error opening current controlling terminal for the process (\\`/dev/tty'): No such device or address\" >&2; exit 127")
	marker := filepath.Join(t.TempDir(), "ran")
	p, err := Launch(t.Context(), "/bin/sh", []string{"-c", "touch " + marker})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if err := p.Wait(); !errors.Is(err, errors.ErrUnsupported) || !strings.Contains(err.Error(), "/dev/tty") {
		t.Errorf("Wait = %v, want errors.ErrUnsupported quoting pkexec", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the helper ran although pkexec could not prompt")
	}
}

func TestLaunchCancelledWhilePromptingReturnsCtxErr(t *testing.T) {
	// A pkexec still waiting for the password: nothing has been started as root yet.
	ttFakePkexec(t, "exec sleep 30")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p, err := Launch(ctx, "/bin/sh", []string{"-c", "exit 0"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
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
}
