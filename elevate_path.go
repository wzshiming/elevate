//go:build darwin || freebsd || linux || windows

package elevate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// resolve returns the absolute path of the program exe names as the calling process would find it: a bare name is looked up in PATH, anything else is taken relative to the working directory. The launcher runs the helper from another directory and with another PATH, so it must be given nothing left to look up.
func resolve(exe string) (string, error) {
	if exe == "" || exe == filepath.Base(exe) {
		path, err := exec.LookPath(exe)
		if err != nil {
			return "", fmt.Errorf("elevate: %w", err)
		}
		exe = path
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return "", fmt.Errorf("elevate: %w", err)
	}
	// ShellExecuteEx completes a missing extension itself, so on windows only it can tell that nothing is there. Any other stat failure may be a directory only root can read.
	if runtime.GOOS != "windows" {
		if _, err := os.Stat(abs); errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("elevate: %w", err)
		}
	}
	return abs, nil
}
