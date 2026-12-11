package elevate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAppleScriptQuotesEveryPath(t *testing.T) {
	got := appleScript("/Applications/My App.app/x", []string{"tun-helper", `/tmp/a'b"c\d/s`}, "")
	const want = `do shell script quoted form of "/Applications/My App.app/x" & " " & quoted form of "tun-helper" & " " & quoted form of "/tmp/a'b\"c\\d/s" with administrator privileges`
	if got != want {
		t.Errorf("appleScript =\n%s\nwant\n%s", got, want)
	}
}

func TestAppleScriptShowsQuotedPrompt(t *testing.T) {
	got := appleScript("/x/app", []string{"install"}, `My "App" needs C:\ access`)
	const want = `do shell script quoted form of "/x/app" & " " & quoted form of "install" with prompt "My \"App\" needs C:\\ access" with administrator privileges`
	if got != want {
		t.Errorf("appleScript =\n%s\nwant\n%s", got, want)
	}
}

func TestLaunchCmdPassesPromptToScript(t *testing.T) {
	args := []string{"tun-helper", "/tmp/s"}
	cmd, err := launchCmd(t.Context(), "/x/app", args, newOptions([]Option{WithPrompt("App needs a tunnel")}))
	want := []string{"/usr/bin/osascript", "-e", appleScript("/x/app", args, "App needs a tunnel")}
	if err != nil || !slices.Equal(cmd.Args, want) {
		t.Errorf("launchCmd = %v, %v; want args %q", cmd, err, want)
	}
}

func TestLaunchCmdRunsOsascriptWithAdministratorPrivileges(t *testing.T) {
	args := []string{"tun-helper", "/tmp/s"}
	cmd, err := launchCmd(t.Context(), "/x/app", args, options{})
	want := []string{"/usr/bin/osascript", "-e", appleScript("/x/app", args, "")}
	if err != nil || !slices.Equal(cmd.Args, want) {
		t.Errorf("launchCmd = %v, %v; want args %q", cmd, err, want)
	}
}

func TestClassifyUserCanceledIsDenied(t *testing.T) {
	if err := classify(1, "0:156: execution error: User canceled. (-128)\n"); !errors.Is(err, ErrDenied) {
		t.Errorf("classify = %v, want ErrDenied", err)
	}
}

func TestClassifyReportsOsascriptErrorNumberAndMessage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		code   int
		stderr string
		want   ExitError
	}{
		{"helper failure", 1, "0:156: execution error: tun-helper: create tun: operation not permitted (1)\n", ExitError{1, "tun-helper: create tun: operation not permitted"}},
		{"unparsed stderr", 1, "tun-helper: create tun: operation not permitted\n", ExitError{1, "tun-helper: create tun: operation not permitted"}},
		{"error number differs from exit code", 1, "0:40: execution error: boom (7)", ExitError{7, "boom"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ee *ExitError
			if err := classify(tc.code, tc.stderr); !errors.As(err, &ee) || *ee != tc.want {
				t.Errorf("classify = %#v, want *ExitError %#v", err, tc.want)
			}
		})
	}
}

// ttOsascript runs script through the real osascript the way Launch does and returns what Wait reports; the scripts given ask for no privileges, so nothing prompts.
func ttOsascript(t *testing.T, script string) error {
	t.Helper()
	p, err := start(t.Context(), exec.CommandContext(t.Context(), "/usr/bin/osascript", "-e", script), classify)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return p.Wait()
}

// ttUnprivileged returns the script Launch would run for exe and args, minus the request for administrator privileges.
func ttUnprivileged(t *testing.T, exe string, args []string) string {
	t.Helper()
	script, found := strings.CutSuffix(appleScript(exe, args, ""), " with administrator privileges")
	if !found {
		t.Fatalf("appleScript = %s, want it to end by asking for administrator privileges", appleScript(exe, args, ""))
	}
	return script
}

func TestOsascriptRunsGeneratedScriptWithArgsUnchanged(t *testing.T) {
	out := filepath.Join(t.TempDir(), "args")
	args := []string{"-c", `printf '%s\n' "$@" > "$0"`, out, "a b", `c"d`, "e'f", `g\h`, "$HOME", "世界"}
	if err := ttOsascript(t, ttUnprivileged(t, "/bin/sh", args)); err != nil {
		t.Fatalf("Wait = %v, want nil", err)
	}
	got, err := os.ReadFile(out)
	if want := "a b\nc\"d\ne'f\ng\\h\n$HOME\n世界\n"; err != nil || string(got) != want {
		t.Errorf("helper saw args %q, %v; want %q", got, err, want)
	}
}

func TestOsascriptHelperFailureIsExitErrorWithItsCodeAndStderr(t *testing.T) {
	var ee *ExitError
	err := ttOsascript(t, ttUnprivileged(t, "/bin/sh", []string{"-c", "echo out; echo boom >&2; exit 3"}))
	if want := (ExitError{3, "boom"}); !errors.As(err, &ee) || *ee != want {
		t.Errorf("Wait = %#v, want *ExitError %#v", err, want)
	}
}

func TestOsascriptSilentHelperFailureKeepsItsCode(t *testing.T) {
	var ee *ExitError
	if err := ttOsascript(t, ttUnprivileged(t, "/bin/sh", []string{"-c", "exit 3"})); !errors.As(err, &ee) || ee.Code != 3 {
		t.Errorf("Wait = %#v, want *ExitError with Code 3", err)
	}
}

func TestOsascriptUserCanceledIsDenied(t *testing.T) {
	// What dismissing the administrator prompt raises.
	if err := ttOsascript(t, "error number -128"); !errors.Is(err, ErrDenied) {
		t.Errorf("Wait = %#v, want ErrDenied", err)
	}
}

func TestOsacompileAcceptsPrivilegedScript(t *testing.T) {
	script := appleScript("/Applications/My App.app/x", []string{"tun-helper", `/tmp/a'b"c\d/s`}, `My "App" needs C:\ access to 安装`)
	out, err := exec.CommandContext(t.Context(), "/usr/bin/osacompile", "-o", filepath.Join(t.TempDir(), "launch.scpt"), "-e", script).CombinedOutput()
	if err != nil {
		t.Errorf("osacompile rejected the script: %v\n%s\n%s", err, out, script)
	}
}
