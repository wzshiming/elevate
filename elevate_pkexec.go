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

// launchCmd returns, unstarted, the pkexec command that asks for administrator privileges and runs exe with args as root.
func launchCmd(ctx context.Context, exe string, args []string) (*exec.Cmd, error) {
	pkexec, err := findPkexec()
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, pkexec, append([]string{exe}, args...)...), nil
}

// classify explains a non-zero pkexec exit, given its exit code and standard error.
func classify(code int, stderr string) error {
	// pkexec exits 126 when the user dismisses the prompt and 127 when authorization fails.
	if code == 126 || code == 127 {
		return ErrDenied
	}
	return &ExitError{Code: code, Stderr: strings.TrimSpace(stderr)}
}
