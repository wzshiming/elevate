//go:build darwin || freebsd || linux

package elevate

import (
	"errors"
	"strings"
	"testing"
)

// ttTail writes each chunk to a tail keeping limit bytes and returns what it kept.
func ttTail(t *testing.T, limit int, chunks ...string) string {
	t.Helper()
	w := &tail{limit: limit}
	for _, c := range chunks {
		if n, err := w.Write([]byte(c)); n != len(c) || err != nil {
			t.Fatalf("Write(%q) = %d, %v; want %d, nil", c, n, err, len(c))
		}
	}
	return w.String()
}

func TestTailKeepsEverythingUnderLimit(t *testing.T) {
	if got, want := ttTail(t, 8, "abc", "de"), "abcde"; got != want {
		t.Errorf("tail = %q, want %q", got, want)
	}
}

func TestTailKeepsExactlyLimit(t *testing.T) {
	if got, want := ttTail(t, 8, "abcd", "efgh"), "abcdefgh"; got != want {
		t.Errorf("tail = %q, want %q", got, want)
	}
}

func TestTailDropsOldestAcrossWrites(t *testing.T) {
	if got, want := ttTail(t, 8, "abcdef", "ghij", "kl"), "efghijkl"; got != want {
		t.Errorf("tail = %q, want %q", got, want)
	}
}

func TestTailKeepsEndOfOversizedWrite(t *testing.T) {
	if got, want := ttTail(t, 4, "xy", "abcdefghij"), "ghij"; got != want {
		t.Errorf("tail = %q, want %q", got, want)
	}
}

func TestTailStartsAtCharacterBoundaryAfterDropping(t *testing.T) {
	// The cut falls inside the three-byte "世".
	if got, want := ttTail(t, 5, "a世界"), "界"; got != want {
		t.Errorf("tail = %q, want %q", got, want)
	}
}

func TestTailKeepsInvalidBytesWhenNothingWasDropped(t *testing.T) {
	if got, want := ttTail(t, 8, "\x80\x80a"), "\x80\x80a"; got != want {
		t.Errorf("tail = %q, want %q", got, want)
	}
}

func TestWaitKeepsOnlyEndOfLongStderr(t *testing.T) {
	var ee *ExitError
	err := ttRunSh(t, "head -c 200000 /dev/zero | tr '\\0' x >&2; echo boom >&2; exit 3")
	if !errors.As(err, &ee) {
		t.Fatalf("Wait = %#v, want *ExitError", err)
	}
	// Trimming the final newline leaves one byte less than the limit.
	if ee.Code != 3 || len(ee.Stderr) != stderrLimit-1 || !strings.HasSuffix(ee.Stderr, "xboom") {
		t.Errorf("Wait = code %d, %d bytes of stderr ending %q; want code 3, %d bytes ending in boom", ee.Code, len(ee.Stderr), ee.Stderr[max(0, len(ee.Stderr)-8):], stderrLimit-1)
	}
}
