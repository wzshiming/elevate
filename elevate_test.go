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

func TestLaunchUsesBrokerWithoutPrompt(t *testing.T) {
	want := stubProc{}
	var gotExe string
	var gotArgs []string
	SetBroker(func(ctx context.Context, exe string, args []string) (Proc, error) {
		gotExe, gotArgs = exe, args
		return want, nil
	})
	t.Cleanup(func() { SetBroker(nil) })
	p, err := Launch(t.Context(), "/x/app", []string{"a", "b"})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if p != Proc(want) {
		t.Errorf("Launch returned %v, want the broker's Proc", p)
	}
	if gotExe != "/x/app" || len(gotArgs) != 2 || gotArgs[0] != "a" || gotArgs[1] != "b" {
		t.Errorf("broker got %q %q, want /x/app [a b]", gotExe, gotArgs)
	}
}

func TestLaunchWithDoneContextSkipsBroker(t *testing.T) {
	called := false
	SetBroker(func(ctx context.Context, exe string, args []string) (Proc, error) {
		called = true
		return stubProc{}, nil
	})
	t.Cleanup(func() { SetBroker(nil) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := Launch(ctx, "/x/app", nil); p != nil || err != context.Canceled {
		t.Errorf("Launch = %v, %v, want nil, context.Canceled", p, err)
	}
	if called {
		t.Error("the broker was called with a done context")
	}
}

func TestLaunchReturnsContextErrorWhenBrokerFailsAfterCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	SetBroker(func(ctx context.Context, exe string, args []string) (Proc, error) {
		cancel()
		return nil, errors.New("broker: gone")
	})
	t.Cleanup(func() { SetBroker(nil) })
	if p, err := Launch(ctx, "/x/app", nil); p != nil || err != context.Canceled {
		t.Errorf("Launch = %v, %v, want nil, context.Canceled", p, err)
	}
}
