//go:build darwin || freebsd || linux

package elevate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/wzshiming/elevate/internal/tail"
)

// stderrLimit is how many bytes of the launcher's standard error are kept: the end, where a failing helper says why.
const stderrLimit = 64 << 10

// IsElevated reports whether the process runs as root.
func IsElevated() bool {
	return os.Geteuid() == 0
}

// Launch starts exe with args as root behind the system's administrator prompt, adjusted by opts, or returns ctx.Err() without starting anything when ctx is already done. It hands the launcher the absolute path of exe, found in the caller's PATH when exe is a bare name, and fails without prompting when no such file exists. Where the launcher itself is not installed it returns an error wrapping errors.ErrUnsupported; a pkexec that is installed but finds nobody to put the prompt to reports the same from Wait.
func Launch(ctx context.Context, exe string, args []string, opts ...Option) (Proc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := resolve(exe)
	if err != nil {
		return nil, err
	}
	cmd, err := launchCmd(ctx, path, args, newOptions(opts))
	if err != nil {
		return nil, err
	}
	return start(ctx, cmd, classify)
}

// cmdProc is a started launcher whose non-zero exit the platform's classify explains.
type cmdProc struct {
	ctx      context.Context
	cmd      *exec.Cmd
	stderr   tail.Writer
	classify func(code int, stderr string) error
	// done closes once the launcher is reaped and its stderr fully read; err then holds cmd.Wait's result.
	done chan struct{}
	err  error
	// once runs wait for the first Wait call; res is what every call reports.
	once sync.Once
	res  error
}

// start runs cmd with stdout discarded and the end of stderr captured unless ctx is already done, and reaps it in the background.
func start(ctx context.Context, cmd *exec.Cmd, classify func(code int, stderr string) error) (Proc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := &cmdProc{ctx: ctx, cmd: cmd, stderr: tail.Writer{Limit: stderrLimit}, classify: classify, done: make(chan struct{})}
	cmd.Stdout = nil
	cmd.Stderr = &p.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("elevate: start %s: %w", cmd.Path, err)
	}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	return p, nil
}

// Wait returns ctx.Err() as soon as ctx is done before the launcher exits; the launcher is then killed, but a helper it already started as root cannot be and keeps running.
// Later calls return the first call's result.
func (p *cmdProc) Wait() error {
	p.once.Do(func() { p.res = p.wait() })
	return p.res
}

func (p *cmdProc) wait() error {
	select {
	case <-p.done:
	case <-p.ctx.Done():
		select {
		case <-p.done:
		default:
			return p.ctx.Err()
		}
	}
	if p.err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(p.err, &ee) && ee.Exited() {
		return p.classify(ee.ExitCode(), p.stderr.String())
	}
	// A launcher killed by a signal after ctx ended was killed for ctx.
	if err := p.ctx.Err(); err != nil {
		return err
	}
	// Killed by anything else, the launcher left no exit code to classify.
	return fmt.Errorf("elevate: wait for %s: %w", filepath.Base(p.cmd.Path), p.err)
}
