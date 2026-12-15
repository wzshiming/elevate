package tail

import "testing"

// ttTail writes each chunk to a tail keeping limit bytes and returns what it kept.
func ttTail(t *testing.T, limit int, chunks ...string) string {
	t.Helper()
	w := &Writer{Limit: limit}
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
