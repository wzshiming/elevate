# elevate

Run a helper program with administrator privileges behind the system's prompt.

[![GoDoc](https://pkg.go.dev/badge/github.com/wzshiming/elevate)](https://pkg.go.dev/github.com/wzshiming/elevate)

## Install

```sh
go get github.com/wzshiming/elevate
```

## Usage

`IsElevated` reports whether the process already has administrator privileges. Otherwise `Launch` starts the helper behind the prompt and `Proc.Wait` reports how it ended: nil on exit code 0, `ErrDenied` when the user declined, `*ExitError` for any other non-zero exit, and `ctx.Err()` when the ctx passed to `Launch` ends first. Where the system has no administrator prompt to show, `Launch` or `Wait` returns an error wrapping `errors.ErrUnsupported`. `Wait` may be called repeatedly and concurrently; every call returns the first one's result. On linux, freebsd, darwin and windows a ctx that is already done makes `Launch` return `ctx.Err()` without prompting.

`Launch` resolves `exe` before it prompts: a bare name is looked up in the caller's `PATH` (never in the working directory), a relative path is taken from the caller's working directory, and the launcher is handed the absolute result. On linux and darwin a path that does not exist fails right there, with an error wrapping `fs.ErrNotExist`.

```go
if elevate.IsElevated() {
	// Already root or administrator: do the privileged work in-process.
	return
}
proc, err := elevate.Launch(context.Background(), "/usr/local/bin/helper", []string{"install"})
if err == nil {
	err = proc.Wait()
}
var exitErr *elevate.ExitError
switch {
case err == nil:
	fmt.Println("helper succeeded")
case errors.Is(err, elevate.ErrDenied):
	fmt.Println("the user declined the prompt")
case errors.As(err, &exitErr):
	fmt.Println("helper exited", exitErr.Code, exitErr.Stderr)
case errors.Is(err, errors.ErrUnsupported):
	fmt.Println("no administrator prompt on this system")
default:
	fmt.Println(err)
}
```

`ExitError.Error()` reads `elevate: helper exited <Code>: <Stderr>`, without the `: <Stderr>` part when `Stderr` is empty.

## Options

`Launch` takes any number of options after `args`; each one is ignored on the systems it does not apply to.

```go
proc, err := elevate.Launch(ctx, "/usr/local/bin/helper", []string{"install"},
	elevate.WithPrompt("My App needs to install its network helper."))
```

| Option | Applies to | Effect |
| --- | --- | --- |
| `WithPrompt(text)` | darwin | The sentence shown above the password field, instead of the default naming osascript |
| `WithParentWindow(hwnd)` | windows | The window that owns the UAC prompt, so the prompt opens in front of it; without it the caller's own window is used when that is in the foreground |
| `WithVisibleWindow()` | windows | Shows the helper's window, which is otherwise hidden; needed by a helper with its own user interface |

## Platforms

| GOOS | `IsElevated` | `Launch` | Denial (`ErrDenied`) | `ExitError` |
| --- | --- | --- | --- | --- |
| linux | euid 0 | `/usr/bin/pkexec <exe> <args…>` | `Wait`: pkexec exits 126 saying `Request dismissed`, or 127 saying `Not authorized` | `Code` is the exit code, `Stderr` the trimmed standard error |
| freebsd | euid 0 | `/usr/local/bin/pkexec <exe> <args…>` | as on linux | as on linux |
| darwin | euid 0 | `/usr/bin/osascript` running `do shell script … with administrator privileges` | `Wait`: AppleScript error -128 ("User canceled") | `Code` and `Stderr` parsed from osascript's `execution error: <message> (<N>)`; otherwise osascript's own exit code and standard error |
| windows | elevated process token | `ShellExecuteEx` with verb `runas` (UAC), hidden window; `Launch` returns at once and `Wait` waits for the prompt to be answered | `Wait`: `ERROR_CANCELLED` (1223) | `Code` is the exit code; `Stderr` is always empty |
| other | euid 0 (false without an euid) | always fails with an error wrapping `errors.ErrUnsupported` | — | — |

## Limits

- pkexec is never taken from `PATH`: on Linux it must be in `/usr/bin` or, for NixOS, in `/run/wrappers/bin`, on FreeBSD in `/usr/local/bin`, where the polkit port installs it. When it is not there `Launch` fails with an error wrapping `errors.ErrUnsupported`.
- Cancelling ctx kills only the launcher (pkexec or osascript); a helper already running as root is not killed.
- On Windows cancelling ctx only stops `Wait`; the elevated process keeps running, and a UAC prompt already shown stays up: a helper the user approves after that still runs, with nobody waiting for it.
- pkexec needs somebody to put the prompt to: polkit itself, and either an authentication agent in the session or a terminal for its own textual one. Without them, as in a container, a service or over ssh without a tty, `Wait` returns an error wrapping `errors.ErrUnsupported` that quotes what pkexec said, and the helper has not run.
- On linux and freebsd a denial, and a pkexec that cannot prompt, are recognised by pkexec's exit code together with its English message on standard error; any other exit 126 or 127 is an `ExitError`, including pkexec's own 127 when the helper cannot be run.
- Do not rely on the helper running in the caller's working directory or seeing its environment: pkexec and `do shell script` start it from another directory with a minimal environment. Only `exe` is made absolute, so pass absolute paths in `args`.
- On linux and darwin a launcher that a signal kills for any reason other than ctx has no exit code; `Wait` then returns neither `ErrDenied` nor `*ExitError` but an error wrapping the `*exec.ExitError` that names the signal.
- The helper's standard output is discarded; of its standard error only the last 64 KiB are kept for `ExitError.Stderr`, so a long-running helper that logs there costs a fixed amount of memory.

## License

Licensed under the MIT License. See [LICENSE](https://github.com/wzshiming/elevate/blob/master/LICENSE) for the full license text.
