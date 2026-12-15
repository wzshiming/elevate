// Package elevate runs a privileged helper: IsElevated reports whether the process already has administrator privileges, Launch otherwise starts the helper behind the system's administrator prompt, and Proc.Wait reports how it ended.
//
// A program that keeps a service running with administrator privileges, as package github.com/wzshiming/elevate/broker serves, can start its helpers through that service without the prompt instead: see Launcher and Fallback.
//
// A helper that talks to the process that launched it can connect back with package github.com/wzshiming/elevate/connect;
// package github.com/wzshiming/elevate/helper launches the program's own executable as such a helper and waits for it to connect.
package elevate

import (
	"context"
	"errors"
	"strconv"
)

// ErrDenied reports that the user declined the administrator prompt.
var ErrDenied = errors.New("elevate: administrator privileges denied")

// Proc is a launched helper.
type Proc interface {
	// Wait blocks until the helper exits and releases its process resources; it returns nil on exit code 0, ErrDenied when the user declined the prompt, ctx.Err() when the ctx passed to Launch is done before the helper exits, an error wrapping errors.ErrUnsupported when the system turned out to have no way to show the prompt, and *ExitError on any other non-zero exit.
	// Wait may be called more than once and from several goroutines at a time; every call returns what the first one did.
	Wait() error
}

// ExitError reports that the helper exited with a non-zero code for a reason other than a declined prompt.
type ExitError struct {
	Code   int
	Stderr string
}

// Error names the exit code and, when present, the helper's standard error.
func (e *ExitError) Error() string {
	msg := "elevate: helper exited " + strconv.Itoa(e.Code)
	if e.Stderr == "" {
		return msg
	}
	return msg + ": " + e.Stderr
}

// Option adjusts one Launch call; each documents the systems it has an effect on and is ignored on the others.
type Option func(*options)

// options is what the Options given to one Launch call add up to; the zero value is Launch without any.
type options struct {
	prompt        string
	parentWindow  uintptr
	visibleWindow bool
}

// newOptions applies opts in order, so a later Option overrides an earlier one of the same kind; nil Options are skipped.
func newOptions(opts []Option) options {
	var o options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o
}

// WithPrompt replaces the sentence the darwin administrator prompt shows above its password field, which otherwise only says that osascript wants to make changes. An empty text keeps that default. Linux and windows word their prompt themselves.
func WithPrompt(text string) Option {
	return func(o *options) { o.prompt = text }
}

// WithParentWindow makes the window with handle hwnd, an HWND, the owner of the windows UAC prompt, so that the prompt opens in front of that window; without it, or with 0, the owner is the caller's own window when that is in the foreground. It has no effect on other systems.
func WithParentWindow(hwnd uintptr) Option {
	return func(o *options) { o.parentWindow = hwnd }
}

// WithVisibleWindow starts the helper with its window shown on windows, where Launch otherwise hides it; a helper with a user interface of its own needs this. It has no effect on other systems.
func WithVisibleWindow() Option {
	return func(o *options) { o.visibleWindow = true }
}

// Launcher starts exe with args with administrator privileges, as Launch does; the Launch fields of helper.Launcher, and of
// the packages that launch their helpers with it, take one. Prompt is the one Launch is, broker.Client.Launch of package
// github.com/wzshiming/elevate/broker one that asks a service with the privileges instead, and Fallback chains them.
type Launcher func(ctx context.Context, exe string, args []string) (Proc, error)

// Prompt returns the Launcher that starts the helper behind the system's administrator prompt, adjusted by opts: Launch.
func Prompt(opts ...Option) Launcher {
	return func(ctx context.Context, exe string, args []string) (Proc, error) {
		return Launch(ctx, exe, args, opts...)
	}
}

// Fallback returns a Launcher that starts the helper with first, and with then when first fails, unless ctx is done by
// then: as Fallback(broker.Client{Path: socket}.Launch, Prompt()) asks a service first and puts up the prompt when the
// service cannot start the helper. A nil first is skipped.
func Fallback(first, then Launcher) Launcher {
	return func(ctx context.Context, exe string, args []string) (Proc, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if first != nil {
			p, err := first(ctx, exe, args)
			if err == nil {
				return p, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		return then(ctx, exe, args)
	}
}
