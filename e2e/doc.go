// Package e2e holds end-to-end tests that run a real helper through the system's real administrator prompt: pkexec and polkit on linux and freebsd, osascript on darwin, UAC on windows.
//
// The tests skip unless ELEVATE_E2E=1, since they need a system set up to answer the prompt: on linux a polkit rule such as testdata/50-elevate-e2e.rules, which approves the user running them without a password; on windows an account whose UAC prompt needs no answer, as on GitHub's runners; on darwin a person at the screen. With ELEVATE_E2E_DENY=1 as well, they also check that a declined prompt is reported as elevate.ErrDenied, which needs the system, or that person, to decline the helper copied to the name elevate-e2e-denied.
//
// The helper is the test binary itself: TestMain runs it as the helper when its first argument is the helper marker.
package e2e
