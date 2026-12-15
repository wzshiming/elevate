package elevate

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestExitErrorTextNamesCodeAndStderr(t *testing.T) {
	if got, want := (&ExitError{Code: 3, Stderr: "boom"}).Error(), "elevate: helper exited 3: boom"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestExitErrorTextOmitsEmptyStderr(t *testing.T) {
	if got, want := (&ExitError{Code: 3}).Error(), "elevate: helper exited 3"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestExitErrorExtractableThroughWrap(t *testing.T) {
	var ee *ExitError
	if !errors.As(fmt.Errorf("wrap: %w", &ExitError{Code: 2}), &ee) {
		t.Fatal("errors.As found no *ExitError")
	}
	if ee.Code != 2 {
		t.Errorf("Code = %d, want 2", ee.Code)
	}
}

func TestErrDeniedText(t *testing.T) {
	if got, want := ErrDenied.Error(), "elevate: administrator privileges denied"; got != want {
		t.Errorf("ErrDenied = %q, want %q", got, want)
	}
}

func TestNewOptionsWithoutOptionsIsZero(t *testing.T) {
	if got := newOptions(nil); got != (options{}) {
		t.Errorf("newOptions(nil) = %+v, want the zero value", got)
	}
}

func TestNewOptionsAppliesEachOption(t *testing.T) {
	got := newOptions([]Option{WithPrompt("why"), WithParentWindow(7), WithVisibleWindow()})
	if want := (options{prompt: "why", parentWindow: 7, visibleWindow: true}); got != want {
		t.Errorf("newOptions = %+v, want %+v", got, want)
	}
}

func TestNewOptionsLaterOptionWinsAndNilIsSkipped(t *testing.T) {
	got := newOptions([]Option{WithPrompt("first"), nil, WithPrompt("second")})
	if want := (options{prompt: "second"}); got != want {
		t.Errorf("newOptions = %+v, want %+v", got, want)
	}
}

// stubProc is a Proc whose Wait returns err.
type stubProc struct{ err error }

func (p stubProc) Wait() error { return p.err }

// recordingLauncher returns a Launcher that records its calls and returns p and err.
func recordingLauncher(calls *[]string, name string, p Proc, err error) Launcher {
	return func(ctx context.Context, exe string, args []string) (Proc, error) {
		*calls = append(*calls, name+" "+exe)
		return p, err
	}
}

func TestFallbackUsesFirstWhenItStarts(t *testing.T) {
	var calls []string
	want := stubProc{}
	l := Fallback(recordingLauncher(&calls, "first", want, nil), recordingLauncher(&calls, "then", nil, errors.New("unused")))
	p, err := l(t.Context(), "/x/app", nil)
	if err != nil || p != Proc(want) {
		t.Fatalf("Fallback = %v, %v; want first's Proc", p, err)
	}
	if len(calls) != 1 || calls[0] != "first /x/app" {
		t.Errorf("calls = %q, want first alone", calls)
	}
}

func TestFallbackUsesThenWhenFirstFails(t *testing.T) {
	var calls []string
	want := stubProc{}
	l := Fallback(recordingLauncher(&calls, "first", nil, errors.New("no service")), recordingLauncher(&calls, "then", want, nil))
	p, err := l(t.Context(), "/x/app", nil)
	if err != nil || p != Proc(want) {
		t.Fatalf("Fallback = %v, %v; want then's Proc", p, err)
	}
	if len(calls) != 2 || calls[1] != "then /x/app" {
		t.Errorf("calls = %q, want first then then", calls)
	}
}

func TestFallbackSkipsNilFirst(t *testing.T) {
	var calls []string
	l := Fallback(nil, recordingLauncher(&calls, "then", stubProc{}, nil))
	if _, err := l(t.Context(), "/x/app", nil); err != nil {
		t.Fatalf("Fallback: %v", err)
	}
	if len(calls) != 1 || calls[0] != "then /x/app" {
		t.Errorf("calls = %q, want then alone", calls)
	}
}

func TestFallbackWithDoneContextCallsNeither(t *testing.T) {
	var calls []string
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	l := Fallback(recordingLauncher(&calls, "first", stubProc{}, nil), recordingLauncher(&calls, "then", stubProc{}, nil))
	if p, err := l(ctx, "/x/app", nil); p != nil || err != context.Canceled {
		t.Errorf("Fallback = %v, %v; want nil, context.Canceled", p, err)
	}
	if len(calls) != 0 {
		t.Errorf("calls = %q, want none", calls)
	}
}

func TestFallbackReturnsContextErrorWhenFirstFailsAfterCancel(t *testing.T) {
	var calls []string
	ctx, cancel := context.WithCancel(t.Context())
	first := func(ctx context.Context, exe string, args []string) (Proc, error) {
		cancel()
		return nil, errors.New("no service")
	}
	l := Fallback(first, recordingLauncher(&calls, "then", stubProc{}, nil))
	if p, err := l(ctx, "/x/app", nil); p != nil || err != context.Canceled {
		t.Errorf("Fallback = %v, %v; want nil, context.Canceled", p, err)
	}
	if len(calls) != 0 {
		t.Errorf("then was called after ctx ended: %q", calls)
	}
}

func TestPromptWithDoneContextIsLaunch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := Prompt(WithPrompt("why"))(ctx, "/x/app", nil); p != nil || err != context.Canceled {
		t.Errorf("Prompt() = %v, %v; want nil, context.Canceled as Launch", p, err)
	}
}
