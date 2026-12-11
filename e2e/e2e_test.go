package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/wzshiming/elevate"
)

// helperMarker, as the first argument of the test binary, makes it run as the helper instead of the tests.
const helperMarker = "-elevate-e2e-helper"

// deniedName is the name of the helper copy that the system set up for ELEVATE_E2E_DENY declines to elevate.
const deniedName = "elevate-e2e-denied"

// promptTimeout bounds every Launch, long enough for a person to answer a prompt by hand.
const promptTimeout = 2 * time.Minute

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == helperMarker {
		os.Exit(helper(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// report is what the helper's report command writes.
type report struct {
	Elevated bool     `json:"elevated"`
	Args     []string `json:"args"`
}

// helper runs one command and returns the exit code:
//
//	report <file> [args…]   writes a report of the helper's privileges and args to file
//	exit <code> <stderr>    writes stderr to standard error and exits with code
//	sleep <duration> <file> sleeps for duration, then creates file
func helper(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "helper: no command")
		return 2
	}
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "report" && len(rest) >= 1:
		data, err := json.Marshal(report{Elevated: elevate.IsElevated(), Args: rest[1:]})
		if err == nil {
			err = os.WriteFile(rest[0], data, 0o644)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			return 2
		}
		return 0
	case cmd == "exit" && len(rest) == 2:
		code, err := strconv.Atoi(rest[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			return 2
		}
		fmt.Fprint(os.Stderr, rest[1])
		return code
	case cmd == "sleep" && len(rest) == 2:
		d, err := time.ParseDuration(rest[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			return 2
		}
		time.Sleep(d)
		if err := os.WriteFile(rest[1], nil, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			return 2
		}
		return 0
	}
	fmt.Fprintf(os.Stderr, "helper: bad command %q\n", args)
	return 2
}

// needE2E skips the test unless ELEVATE_E2E=1.
func needE2E(t *testing.T) {
	t.Helper()
	if os.Getenv("ELEVATE_E2E") != "1" {
		t.Skip("set ELEVATE_E2E=1 on a system set up to answer the administrator prompt")
	}
}

// launch runs the helper exe with the command args through elevate.Launch and waits for it, within promptTimeout.
func launch(t *testing.T, exe string, args ...string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), promptTimeout)
	defer cancel()
	proc, err := elevate.Launch(ctx, exe, append([]string{helperMarker}, args...), elevate.WithPrompt("The elevate e2e tests need to run their helper."))
	if err != nil {
		return err
	}
	return proc.Wait()
}

// self returns the path of the running test binary.
func self(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// copySelf copies the test binary to a new directory under name, with the executable suffix of the system, and returns the copy's path.
func copySelf(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	src, err := os.Open(self(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	path := filepath.Join(t.TempDir(), name)
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// readReport reads what the helper's report command wrote to path.
func readReport(t *testing.T, path string) report {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("the helper wrote no report: %v", err)
	}
	var r report
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("report %q: %v", data, err)
	}
	return r
}

func TestHelperRunsElevated(t *testing.T) {
	needE2E(t)
	out := filepath.Join(t.TempDir(), "report.json")
	if err := launch(t, self(t), "report", out); err != nil {
		t.Fatalf("Launch and Wait = %v, want nil", err)
	}
	if r := readReport(t, out); !r.Elevated {
		t.Error("the helper did not run elevated")
	}
}

func TestArgumentsArriveUnchanged(t *testing.T) {
	needE2E(t)
	out := filepath.Join(t.TempDir(), "report.json")
	args := []string{"plain", "two words", "", `"double"`, "'single'", `back\slash\`, `trailing\\`, "$HOME", "%PATH%", "`tick`", "a;b&c|d", "ü 中文", "-flag=x"}
	if err := launch(t, self(t), append([]string{"report", out}, args...)...); err != nil {
		t.Fatalf("Launch and Wait = %v, want nil", err)
	}
	if got := readReport(t, out).Args; !slices.Equal(got, args) {
		t.Errorf("the helper got args %q, want %q", got, args)
	}
}

func TestNonZeroExitIsExitError(t *testing.T) {
	needE2E(t)
	err := launch(t, self(t), "exit", "3", "boom")
	var ee *elevate.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("Launch and Wait = %v, want an *elevate.ExitError", err)
	}
	// The UAC launch has no way to the helper's standard error.
	wantStderr := "boom"
	if runtime.GOOS == "windows" {
		wantStderr = ""
	}
	if ee.Code != 3 || ee.Stderr != wantStderr {
		t.Errorf("ExitError = %+v, want Code 3 and Stderr %q", ee, wantStderr)
	}
}

func TestBareNameIsFoundInPath(t *testing.T) {
	needE2E(t)
	exe := copySelf(t, "elevate-e2e-helper")
	t.Setenv("PATH", filepath.Dir(exe)+string(os.PathListSeparator)+os.Getenv("PATH"))
	out := filepath.Join(t.TempDir(), "report.json")
	if err := launch(t, "elevate-e2e-helper", "report", out); err != nil {
		t.Fatalf("Launch and Wait = %v, want nil", err)
	}
	if r := readReport(t, out); !r.Elevated {
		t.Error("the helper did not run elevated")
	}
}

func TestCancelledWaitReturnsCtxErr(t *testing.T) {
	needE2E(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Cancelling cannot kill a helper that already runs elevated, so it outlives the wait. It runs from a copy, and the test waits for it to finish, since windows cannot delete the file of a running program.
	exe := copySelf(t, "elevate-e2e-sleeper")
	done := filepath.Join(t.TempDir(), "done")
	proc, err := elevate.Launch(ctx, exe, []string{helperMarker, "sleep", "3s", done})
	if err != nil {
		t.Fatalf("Launch = %v, want nil", err)
	}
	time.AfterFunc(time.Second, cancel)
	start := time.Now()
	if err := proc.Wait(); !errors.Is(err, context.Canceled) {
		t.Errorf("Wait = %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Wait returned after %v, want it soon after the cancel", took)
	}
	waitForFile(t, done, promptTimeout)
}

// waitForFile waits until path exists, failing the test after timeout.
func waitForFile(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(timeout); ; time.Sleep(100 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the helper did not create %s within %v", path, timeout)
		}
	}
}

func TestDeclinedPromptIsErrDenied(t *testing.T) {
	needE2E(t)
	if os.Getenv("ELEVATE_E2E_DENY") != "1" {
		t.Skip("set ELEVATE_E2E_DENY=1 where the prompt for " + deniedName + " is declined")
	}
	out := filepath.Join(t.TempDir(), "report.json")
	if err := launch(t, copySelf(t, deniedName), "report", out); !errors.Is(err, elevate.ErrDenied) {
		t.Errorf("Launch and Wait = %v, want elevate.ErrDenied", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the declined helper ran anyway")
	}
}
