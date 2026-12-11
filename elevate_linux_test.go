package elevate

import (
	"slices"
	"testing"
)

func TestPkexecIsLookedForInFixedSystemDirectories(t *testing.T) {
	if want := []string{"/usr/bin/pkexec", "/run/wrappers/bin/pkexec"}; !slices.Equal(pkexecPaths, want) {
		t.Errorf("pkexecPaths = %q, want %q", pkexecPaths, want)
	}
}
