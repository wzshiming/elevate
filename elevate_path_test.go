//go:build darwin || freebsd || linux || windows

package elevate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// ttProgram writes an executable file into a new directory and returns the directory and the file's name.
func ttProgram(t *testing.T) (dir, name string) {
	t.Helper()
	dir, name = t.TempDir(), "elevate-tt-helper"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, name
}

func TestResolveLooksUpBareNameInPath(t *testing.T) {
	dir, name := ttProgram(t)
	t.Setenv("PATH", dir)
	got, err := resolve(name)
	if want := filepath.Join(dir, name); err != nil || got != want {
		t.Errorf("resolve(%q) = %q, %v; want %q", name, got, err, want)
	}
}

func TestResolveRejectsBareNameMissingFromPath(t *testing.T) {
	_, name := ttProgram(t)
	t.Setenv("PATH", t.TempDir())
	if got, err := resolve(name); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("resolve(%q) = %q, %v; want exec.ErrNotFound", name, got, err)
	}
}

func TestResolveDoesNotTakeBareNameFromWorkingDirectory(t *testing.T) {
	dir, name := ttProgram(t)
	t.Chdir(dir)
	t.Setenv("PATH", t.TempDir())
	if got, err := resolve(name); err == nil {
		t.Errorf("resolve(%q) = %q, want an error for a program only in the working directory", name, got)
	}
}

func TestResolveMakesRelativePathAbsolute(t *testing.T) {
	dir, name := ttProgram(t)
	t.Chdir(dir)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolve("." + string(filepath.Separator) + name)
	if want := filepath.Join(wd, name); err != nil || got != want {
		t.Errorf("resolve = %q, %v; want %q", got, err, want)
	}
}

func TestResolveRejectsEmptyName(t *testing.T) {
	if got, err := resolve(""); err == nil {
		t.Errorf("resolve(\"\") = %q, want an error", got)
	}
}
