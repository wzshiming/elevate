package elevate

import (
	"slices"
	"testing"
)

func TestPkexecIsLookedForInFixedSystemDirectories(t *testing.T) {
	if want := []string{"/usr/local/bin/pkexec"}; !slices.Equal(pkexecPaths, want) {
		t.Errorf("pkexecPaths = %q, want %q", pkexecPaths, want)
	}
}
