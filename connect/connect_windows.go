package connect

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// socketDir makes a new directory for the socket of a Listener whose access list, protected from what it would inherit, lets in this user, SYSTEM and the Administrators group alone.
// The helper UAC starts may run as another user, an administrator; the Administrators group is what lets it in.
func socketDir() (string, error) {
	dir, err := os.MkdirTemp("", "elevate-")
	if err != nil {
		return "", err
	}
	if len(dir+`\s`) > maxSocketPath {
		_ = os.Remove(dir)
		return "", fmt.Errorf("connect: the temporary directory %s is too long to hold a Unix socket", dir)
	}
	if err := restrict(dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// restrict replaces the access list of dir, and of what is made in it, with full control for this user, SYSTEM and the Administrators group.
func restrict(dir string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
