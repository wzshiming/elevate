//go:build freebsd || linux

package elevate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// findPkexec returns the first of pkexecPaths, the system's fixed places for pkexec, that exists, or an error wrapping errors.ErrUnsupported when none does.
func findPkexec() (string, error) {
	for _, path := range pkexecPaths {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("elevate: no pkexec at %s: %w", strings.Join(pkexecPaths, " or "), errors.ErrUnsupported)
}

// launchCmd returns, unstarted, the pkexec command that asks for administrator privileges and runs exe with args as root; no option applies to pkexec.
func launchCmd(ctx context.Context, exe string, args []string, _ options) (*exec.Cmd, error) {
	pkexec, err := findPkexec()
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, pkexec, append([]string{exe}, args...)...), nil
}

// pkexec says one of these on standard error when authorization itself fails, which tells that apart from a helper, or pkexec for another reason, exiting with the same code.
const (
	pkexecDismissed     = "Error executing command as another user: Request dismissed"
	pkexecNotAuthorized = "Error executing command as another user: Not authorized"
)

// classify explains a non-zero pkexec exit, given its exit code and standard error.
func classify(code int, stderr string) error {
	// pkexec exits 126 when the user dismisses the prompt and 127 when authorization fails; it also exits 127 when it cannot find or run exe.
	if code == 126 && strings.Contains(stderr, pkexecDismissed) || code == 127 && strings.Contains(stderr, pkexecNotAuthorized) {
		return ErrDenied
	}
	return &ExitError{Code: code, Stderr: strings.TrimSpace(stderr)}
}
