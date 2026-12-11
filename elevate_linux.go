package elevate

// pkexecPaths are the places pkexec is installed to, in the order tried. They are fixed rather than looked up in PATH, so that nothing the user can write to stands in for the program that asks for the password; NixOS keeps its setuid wrappers in /run/wrappers/bin.
var pkexecPaths = []string{"/usr/bin/pkexec", "/run/wrappers/bin/pkexec"}
