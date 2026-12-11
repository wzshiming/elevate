package elevate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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

func TestPkexecIsLookedForInFixedSystemDirectories(t *testing.T) {
	if want := []string{"/usr/bin/pkexec", "/run/wrappers/bin/pkexec"}; !slices.Equal(pkexecPaths, want) {
		t.Errorf("pkexecPaths = %q, want %q", pkexecPaths, want)
	}
}

func TestLaunchCmdRunsPkexec(t *testing.T) {
	pkexec := ttFile(t, "pkexec")
	ttPkexecPaths(t, pkexec)
	cmd, err := launchCmd(t.Context(), "/x/app", []string{"tun-helper", "/tmp/s"})
	want := []string{pkexec, "/x/app", "tun-helper", "/tmp/s"}
	if err != nil || !slices.Equal(cmd.Args, want) {
		t.Errorf("launchCmd = %v, %v; want args %q", cmd, err, want)
	}
}

func TestLaunchCmdPrefersEarlierPkexec(t *testing.T) {
	first, second := ttFile(t, "pkexec"), ttFile(t, "pkexec")
	ttPkexecPaths(t, first, second)
	if cmd, err := launchCmd(t.Context(), "/x/app", nil); err != nil || cmd.Path != first {
		t.Errorf("launchCmd = %v, %v; want it to run %s", cmd, err, first)
	}
}

func TestLaunchCmdFallsBackToLaterPkexec(t *testing.T) {
	second := ttFile(t, "pkexec")
	ttPkexecPaths(t, filepath.Join(t.TempDir(), "pkexec"), second)
	if cmd, err := launchCmd(t.Context(), "/x/app", nil); err != nil || cmd.Path != second {
		t.Errorf("launchCmd = %v, %v; want it to run %s", cmd, err, second)
	}
}

func TestLaunchWithoutPkexecIsUnsupported(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "pkexec")
	ttPkexecPaths(t, missing)
	p, err := Launch(t.Context(), "/x/app", nil)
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
	for _, script := range []string{"exit 126", "exit 127"} {
		if err := ttRunSh(t, script); !errors.Is(err, ErrDenied) {
			t.Errorf("Wait after %q = %v, want ErrDenied", script, err)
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
	for _, code := range []int{126, 127} {
		if err := classify(code, "Error executing command as another user: Request dismissed\n"); !errors.Is(err, ErrDenied) {
			t.Errorf("classify(%d) = %v, want ErrDenied", code, err)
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
