package elevate

// pkexecPaths are the places pkexec is installed to, in the order tried. They are fixed rather than looked up in PATH, so that nothing the user can write to stands in for the program that asks for the password; the polkit port installs under /usr/local.
var pkexecPaths = []string{"/usr/local/bin/pkexec"}
