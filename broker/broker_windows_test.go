package broker

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// otherUser is the SID of the Null SID, which nobody runs the tests as.
const otherUser = "S-1-0-0"

func currentUser(t *testing.T) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return user.User.Sid.String()
}

// socketDir returns a directory for a socket that Listen may restrict, and that the test can remove again once it did.
func socketDir(t *testing.T) string {
	t.Helper()
	parent, err := os.MkdirTemp("", "broker")
	if err != nil {
		t.Fatal(err)
	}
	dir := parent + `\b`
	t.Cleanup(func() {
		// Listen took this user's right to delete; the owner may still give it back.
		if sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + currentUser(t) + ")"); err == nil {
			if dacl, _, err := sd.DACL(); err == nil {
				_ = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
			}
		}
		_ = os.RemoveAll(parent)
	})
	return dir
}
