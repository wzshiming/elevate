// Package elevate runs a privileged helper: IsElevated reports whether the process already has administrator privileges, Launch otherwise starts the helper behind the system's administrator prompt, and Proc.Wait reports how it ended.
//
// A program that keeps a service running with administrator privileges, as package github.com/wzshiming/elevate/broker serves, can have Launch start its helpers through that service without the prompt: see SetBroker.
//
// A helper that talks to the process that launched it can connect back with package github.com/wzshiming/elevate/connect;
// package github.com/wzshiming/elevate/helper launches the program's own executable as such a helper and waits for it to connect.
package elevate

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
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

// Broker starts exe with args with administrator privileges without the system's prompt, as a service that has them does for the processes it trusts.
// It returns an error when it cannot start them, which makes Launch put up the prompt instead; Proc.Wait reports how a helper it started ended, as for one Launch started behind the prompt.
type Broker func(ctx context.Context, exe string, args []string) (Proc, error)

// broker is what SetBroker set last, nil for none.
var broker atomic.Pointer[Broker]

// SetBroker makes Launch try b before the prompt; nil, as at the start, makes Launch put up the prompt alone. It is safe to call while Launch runs.
func SetBroker(b Broker) {
	if b == nil {
		broker.Store(nil)
		return
	}
	broker.Store(&b)
}

// Launch starts exe with args with administrator privileges, or returns ctx.Err() without starting anything when ctx is already done.
// With a Broker set by SetBroker, the Broker starts them, without a prompt; when it cannot, or with none, they start behind the system's administrator prompt, adjusted by opts:
// on darwin an osascript prompt, on linux and freebsd pkexec's, and on windows UAC's, each of which hands the launcher the absolute path of exe, found in the caller's PATH when exe is a bare name, and fails without prompting when no such file exists.
// On darwin, linux and freebsd, where the launcher itself is not installed it returns an error wrapping errors.ErrUnsupported, and a pkexec that is installed but finds nobody to put the prompt to reports the same from Wait;
// on windows it returns at once, and Wait reports whether the user approved the UAC prompt, which ctx cannot take down once shown. Other systems have no prompt, and report errors.ErrUnsupported.
func Launch(ctx context.Context, exe string, args []string, opts ...Option) (Proc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b := broker.Load(); b != nil {
		p, err := (*b)(ctx, exe, args)
		if err == nil {
			return p, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return prompt(ctx, exe, args, opts...)
}
