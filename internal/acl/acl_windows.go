// Package acl sets the access lists of the directories whose sockets let in only some accounts.
package acl

import "golang.org/x/sys/windows"

// Restrict replaces the access list of the file or directory at path with the one of sddl, a security descriptor in
// the Security Descriptor Definition Language, protected from what path would inherit from its parent.
func Restrict(path, sddl string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
