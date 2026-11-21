package ui

import (
	stdlog "log"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// While a post runs (phase 32b) the PC must not sleep, and a shutdown or sign-out must not cut
// the records under way. Wails v2.17 does not handle WM_QUERYENDSESSION, so the post gets its
// own hidden top-level window (message-only windows do not receive that broadcast) on a locked
// OS thread, because SetThreadExecutionState and a window's messages belong to one thread:
//   - ES_CONTINUOUS|ES_SYSTEM_REQUIRED keeps the PC awake until the post ends;
//   - ShutdownBlockReasonCreate names the post on the "apps are preventing shutdown" screen;
//   - WM_QUERYENDSESSION is refused and the post is stopped after the current records, so the
//     run ends with its summary; once it has, the window is gone and the shutdown can go on.

var (
	user32                         = windows.NewLazySystemDLL("user32.dll")
	kernel32                       = windows.NewLazySystemDLL("kernel32.dll")
	procSetThreadExecutionState    = kernel32.NewProc("SetThreadExecutionState")
	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procGetMessageW                = user32.NewProc("GetMessageW")
	procTranslateMessage           = user32.NewProc("TranslateMessage")
	procDispatchMessageW           = user32.NewProc("DispatchMessageW")
	procPostMessageW               = user32.NewProc("PostMessageW")
	procPostQuitMessage            = user32.NewProc("PostQuitMessage")
	procShutdownBlockReasonCreate  = user32.NewProc("ShutdownBlockReasonCreate")
	procShutdownBlockReasonDestroy = user32.NewProc("ShutdownBlockReasonDestroy")
)

const (
	esContinuous      = 0x80000000
	esSystemRequired  = 0x00000001
	wmDestroy         = 0x0002
	wmQueryEndSession = 0x0011
	wmEndPost         = 0x0400 + 32 // WM_USER+32: the post ended, close the window
	blockReason       = "Posting to OPERA Cloud: stopping after the records being sent"
	awakeClass        = "oxi2ohipPostGuard"
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	ptX     int32
	ptY     int32
	private uint32
}

var (
	classOnce sync.Once
	classErr  error
	guardsMu  sync.Mutex
	guards    = map[uintptr]func(){} // hwnd -> stop of its post
)

// guardProc is the window procedure of the hidden post windows.
func guardProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmQueryEndSession:
		guardsMu.Lock()
		stop := guards[hwnd]
		guardsMu.Unlock()
		stdlog.Printf("Windows is shutting down or signing out during a post: stopping after the current records")
		if stop != nil {
			stop()
		}
		return 0 // FALSE: not yet, the post is still draining
	case wmEndPost:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func registerGuardClass() error {
	classOnce.Do(func() {
		name, _ := windows.UTF16PtrFromString(awakeClass)
		wc := wndClassEx{wndProc: windows.NewCallback(guardProc), className: name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			classErr = err
		}
	})
	return classErr
}

// awakeGuard is the hidden window of one post.
type awakeGuard struct {
	hwnd uintptr
	done chan struct{}
}

// startGuard opens the window on its own locked thread and returns once it exists.
func startGuard(stop func()) (*awakeGuard, error) {
	if err := registerGuardClass(); err != nil {
		return nil, err
	}
	g := &awakeGuard{done: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		defer close(g.done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		procSetThreadExecutionState.Call(esContinuous | esSystemRequired)
		defer procSetThreadExecutionState.Call(esContinuous)
		class, _ := windows.UTF16PtrFromString(awakeClass)
		title, _ := windows.UTF16PtrFromString("V5OC post")
		hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0, 0, 0, 0, 0, 0, 0, 0, 0)
		if hwnd == 0 {
			ready <- err
			return
		}
		guardsMu.Lock()
		guards[hwnd] = stop
		guardsMu.Unlock()
		reason, _ := windows.UTF16PtrFromString(blockReason)
		procShutdownBlockReasonCreate.Call(hwnd, uintptr(unsafe.Pointer(reason)))
		g.hwnd = hwnd
		ready <- nil
		var m winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		procShutdownBlockReasonDestroy.Call(hwnd)
		guardsMu.Lock()
		delete(guards, hwnd)
		guardsMu.Unlock()
	}()
	if err := <-ready; err != nil {
		<-g.done
		return nil, err
	}
	return g, nil
}

// close ends the guard: shutdown no longer blocked, the PC may sleep again.
func (g *awakeGuard) close() {
	procPostMessageW.Call(g.hwnd, wmEndPost, 0, 0)
	<-g.done
}

// keepAwake guards a post until the returned func is called. A guard that cannot start is
// logged and the post goes on without it.
func keepAwake(stop func()) func() {
	g, err := startGuard(stop)
	if err != nil {
		stdlog.Printf("post: sleep and shutdown guard not started: %v", err)
		return func() {}
	}
	return g.close
}
