package elevate

import (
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
