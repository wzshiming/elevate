package elevate

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	seeMaskFlagNoUI       = 0x00000400
)

// shellExecuteInfo is SHELLEXECUTEINFOW, which x/sys/windows lacks.
type shellExecuteInfo struct {
	cbSize        uint32
	fMask         uint32
	hwnd          windows.HWND
	verb          *uint16
	file          *uint16
	parameters    *uint16
	directory     *uint16
	show          int32
	instApp       windows.Handle
	idList        uintptr
	class         *uint16
	keyClass      windows.Handle
	hotKey        uint32
	iconOrMonitor windows.Handle
	process       windows.Handle
}

var (
	procShellExecuteExW  = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
	procGetConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")
)

// ownerWindow returns the window the UAC prompt should belong to, or 0 for none. A prompt without an owner may open minimized, as a flashing taskbar button, even while the user is looking at the program that asked for it.
func ownerWindow() windows.HWND {
	foreground := windows.GetForegroundWindow()
	if foreground == 0 {
		return 0
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(foreground, &pid); err != nil {
		pid = 0
	}
	console, _, _ := procGetConsoleWindow.Call()
	return pickOwner(foreground, pid, windows.GetCurrentProcessId(), windows.HWND(console))
}

// pickOwner returns foreground, the window the user is working in, when it is this program's: a window of the process self, or the console the process is attached to, which belongs to the console host. Somebody else's window is never borrowed.
func pickOwner(foreground windows.HWND, foregroundPID, self uint32, console windows.HWND) windows.HWND {
	if foreground != 0 && (foregroundPID == self || foreground == console) {
		return foreground
	}
	return 0
}

// IsElevated reports whether the process token is elevated.
func IsElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// procHandle is a process handle that is closed once however often close is asked for.
type procHandle struct {
	h    windows.Handle
	once sync.Once
}

func (h *procHandle) close() {
	h.once.Do(func() { _ = windows.CloseHandle(h.h) })
}

// winProc is a process Launch asked the shell to start; it owns the process handle once the shell has returned one.
type winProc struct {
	ctx context.Context
	// started closes once ShellExecuteEx has returned, which is when the user has answered the UAC prompt; h or startErr is set by then.
	started  chan struct{}
	h        *procHandle
	startErr error
	once     sync.Once
	err      error
}

// newWinProc wraps a process that has already started.
func newWinProc(ctx context.Context, h windows.Handle) *winProc {
	p := &winProc{ctx: ctx, started: make(chan struct{})}
	p.adopt(h)
	close(p.started)
	return p
}

// adopt takes over h, which Wait closes, or the garbage collector once the Proc is dropped without a Wait.
func (p *winProc) adopt(h windows.Handle) {
	p.h = &procHandle{h: h}
	runtime.AddCleanup(p, (*procHandle).close, p.h)
}

// closeHandle closes the process handle if the shell returned one.
func (p *winProc) closeHandle() {
	if p.h != nil {
		p.h.close()
	}
}

// Wait waits for the user to answer the UAC prompt and for the process to exit, or for ctx to be done, whichever comes first, and then closes the process handle; a done ctx neither takes the prompt down nor terminates the elevated process, which keeps running.
// Later calls return the first call's result.
func (p *winProc) Wait() error {
	p.once.Do(func() { p.err = p.wait() })
	return p.err
}

func (p *winProc) wait() error {
	select {
	case <-p.started:
	case <-p.ctx.Done():
		select {
		case <-p.started:
		default:
			// The prompt is still up; whenever it is answered nobody waits any more, so the handle is closed then.
			go func() {
				<-p.started
				p.closeHandle()
			}()
			return p.ctx.Err()
		}
	}
	defer p.closeHandle()
	if p.startErr != nil {
		return p.startErr
	}
	return p.waitExit()
}

// waitExit waits for the started process to exit or for ctx to be done.
func (p *winProc) waitExit() error {
	done, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return fmt.Errorf("elevate: CreateEvent: %w", err)
	}
	defer func() { _ = windows.CloseHandle(done) }()
	fired := make(chan struct{})
	stop := context.AfterFunc(p.ctx, func() {
		_ = windows.SetEvent(done)
		close(fired)
	})
	// The event must outlive a SetEvent already under way.
	defer func() {
		if !stop() {
			<-fired
		}
	}()

	event, err := windows.WaitForMultipleObjects([]windows.Handle{p.h.h, done}, false, windows.INFINITE)
	if err != nil {
		return fmt.Errorf("elevate: WaitForMultipleObjects: %w", err)
	}
	if event != windows.WAIT_OBJECT_0 {
		return p.ctx.Err()
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.h.h, &code); err != nil {
		return fmt.Errorf("elevate: GetExitCodeProcess: %w", err)
	}
	if code != 0 {
		return &ExitError{Code: int(code)}
	}
	return nil
}

// shellExecuteInfoFor describes running exe with args through the runas verb, returning the process handle. The prompt is owned by the window o names or else by the caller's window if that is in the foreground, and the process is hidden unless o shows it.
func shellExecuteInfoFor(exe string, args []string, o options) (shellExecuteInfo, error) {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return shellExecuteInfo{}, err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return shellExecuteInfo{}, err
	}
	params, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return shellExecuteInfo{}, err
	}
	owner := windows.HWND(o.parentWindow)
	if owner == 0 {
		owner = ownerWindow()
	}
	info := shellExecuteInfo{
		fMask:      seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI,
		hwnd:       owner,
		verb:       verb,
		file:       file,
		parameters: params,
		show:       windows.SW_HIDE,
	}
	if o.visibleWindow {
		info.show = windows.SW_SHOWNORMAL
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	return info, nil
}

// Launch asks for exe to be run with args elevated, adjusted by opts, and returns at once, or returns ctx.Err() without prompting when ctx is already done; the returned Proc's Wait reports whether the user approved the UAC prompt, which ctx cannot take down once shown, and how the process ended. It hands the shell the absolute path of exe, found in the caller's PATH when exe is a bare name.
func Launch(ctx context.Context, exe string, args []string, opts ...Option) (Proc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := resolve(exe)
	if err != nil {
		return nil, err
	}
	info, err := shellExecuteInfoFor(path, args, newOptions(opts))
	if err != nil {
		return nil, err
	}
	p := &winProc{ctx: ctx, started: make(chan struct{})}
	go func() {
		defer close(p.started)
		h, err := shellExecute(&info)
		if err != nil {
			p.startErr = err
			return
		}
		p.adopt(h)
	}()
	return p, nil
}

// shellExecute runs what info describes and returns the handle of the process started; it does not return before the user has answered the UAC prompt.
func shellExecute(info *shellExecuteInfo) (windows.Handle, error) {
	// ShellExecuteEx may use COM, which wants an initialized apartment on the calling thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil || err == windows.Errno(windows.S_FALSE) {
		defer windows.CoUninitialize()
	}
	ok, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(info)))
	if ok == 0 {
		return 0, shellExecuteError(callErr, info.instApp)
	}
	if info.process == 0 {
		return 0, errors.New("elevate: ShellExecuteEx started no process")
	}
	return info.process, nil
}

// shellExecuteError reports a failed ShellExecuteEx from its last error, falling back to the SE_ERR code in hInstApp when the last error is unset, and ErrDenied when the user declined the prompt.
func shellExecuteError(lastErr error, instApp windows.Handle) error {
	if errors.Is(lastErr, windows.ERROR_CANCELLED) {
		return ErrDenied
	}
	if lastErr == nil || errors.Is(lastErr, windows.Errno(0)) {
		return fmt.Errorf("elevate: ShellExecuteEx runas failed with SE_ERR %d", instApp)
	}
	return fmt.Errorf("elevate: ShellExecuteEx runas: %w", lastErr)
}
