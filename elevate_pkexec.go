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

// pkexec says one of these on standard error, exiting 127, when it has nobody to put the prompt to: polkit cannot be reached, as in a container without the system bus, or no authentication agent runs in the session and there is no terminal for pkexec's own textual one, as in a service or over ssh without a tty.
var pkexecCannotPrompt = []string{
	"Error getting authority:",
	"Error creating textual authentication agent:",
	"Error executing command as another user: No authentication agent found.",
}

// classify explains a non-zero pkexec exit, given its exit code and standard error.
func classify(code int, stderr string) error {
	// pkexec exits 126 when the user dismisses the prompt and 127 when authorization fails; it also exits 127 when it cannot find or run exe, or cannot prompt at all.
	if code == 126 && strings.Contains(stderr, pkexecDismissed) || code == 127 && strings.Contains(stderr, pkexecNotAuthorized) {
		return ErrDenied
	}
	if code == 127 {
		for _, msg := range pkexecCannotPrompt {
			if strings.Contains(stderr, msg) {
				return fmt.Errorf("elevate: pkexec cannot prompt: %s: %w", strings.TrimSpace(stderr), errors.ErrUnsupported)
			}
		}
	}
	return &ExitError{Code: code, Stderr: strings.TrimSpace(stderr)}
}
