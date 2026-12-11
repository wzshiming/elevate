package connect

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// TestSocketDirIsPrivate checks that the directory of a Listener's socket lets in this user, SYSTEM and the Administrators group alone, inheriting nothing.
func TestSocketDirIsPrivate(t *testing.T) {
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	sd, err := windows.GetNamedSecurityInfo(filepath.Dir(l.Args()[0]), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("the access list of the socket's directory, %s, inherits from its parent", sd)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	allowed := []*windows.SID{user.User.Sid}
	for _, name := range []string{"SY", "BA"} {
		sid, err := windows.StringToSid(name)
		if err != nil {
			t.Fatal(err)
		}
		allowed = append(allowed, sid)
	}
	sddl := sd.String()
	for _, ace := range strings.Split(strings.TrimPrefix(sddl[strings.Index(sddl, "("):], "("), "(") {
		fields := strings.Split(strings.TrimSuffix(ace, ")"), ";")
		// SDDL names some SIDs by an alias, such as LA for the built-in Administrator, so compare the SIDs rather than their text.
		var sid *windows.SID
		if len(fields) == 6 && fields[0] == "A" {
			sid, _ = windows.StringToSid(fields[5])
		}
		if sid == nil || !slices.ContainsFunc(allowed, sid.Equals) {
			t.Errorf("the access list of the socket's directory, %s, has the entry %s", sddl, ace)
		}
	}
}
