//go:build windows

package inspect

import (
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32           = windows.NewLazySystemDLL("user32.dll")
	procGetWindowTxt = user32.NewProc("GetWindowTextW")
	procPeekMessage  = user32.NewProc("PeekMessageW")
	procTranslateMsg = user32.NewProc("TranslateMessage")
	procDispatchMsg  = user32.NewProc("DispatchMessageW")
)

// bridgeDLL is the Access Bridge of the probe's own bitness (the -32 DLL for a 386 build).
func bridgeDLL() *windows.LazyDLL {
	name := "WindowsAccessBridge-64.dll"
	if runtime.GOARCH == "386" {
		name = "WindowsAccessBridge-32.dll"
	}
	return windows.NewLazyDLL(name)
}

// accessibleContextInfo mirrors AccessibleContextInfo of AccessBridgePackages.h.
type accessibleContextInfo struct {
	Name                 [1024]uint16
	Description          [1024]uint16
	Role                 [256]uint16
	RoleEnUS             [256]uint16
	States               [256]uint16
	StatesEnUS           [256]uint16
	IndexInParent        int32
	ChildrenCount        int32
	X, Y, Width, Height  int32
	AccessibleComponent  int32
	AccessibleAction     int32
	AccessibleSelection  int32
	AccessibleText       int32
	AccessibleInterfaces int32
}

type bridge struct {
	run, isJava, fromHWND, info, child, release *windows.LazyProc
}

// JOBJECT64 is a jlong in both the -32 and the -64 bridge DLL (only the legacy DLL, not used
// here, has 32-bit handles). On 386 a 64-bit argument takes two stack words and a 64-bit result
// comes back in EDX:EAX.
const is386 = unsafe.Sizeof(uintptr(0)) == 4

func obj(o uint64) []uintptr {
	if is386 {
		return []uintptr{uintptr(uint32(o)), uintptr(uint32(o >> 32))}
	}
	return []uintptr{uintptr(o)}
}

func objResult(r1, r2 uintptr) uint64 {
	if is386 {
		return uint64(uint32(r1)) | uint64(uint32(r2))<<32
	}
	return uint64(r1)
}

func args(parts ...[]uintptr) []uintptr {
	var out []uintptr
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func one(v uintptr) []uintptr { return []uintptr{v} }

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      [2]int32
}

// Run lists the Java windows and, with Options.Title, prints the tree of the first matching one.
// The bridge only answers on the thread that started it, after window messages were pumped.
func Run(w io.Writer, o Options) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dll := bridgeDLL()
	if err := dll.Load(); err != nil {
		return fmt.Errorf("%s not found: install or switch on the Java Access Bridge (jabswitch -enable) for the Java of the OPERA client, with the same bitness as probe.exe (%s): %w", dll.Name, runtime.GOARCH, err)
	}
	b := bridge{run: dll.NewProc("Windows_run"), isJava: dll.NewProc("isJavaWindow"),
		fromHWND: dll.NewProc("getAccessibleContextFromHWND"), info: dll.NewProc("getAccessibleContextInfo"),
		child: dll.NewProc("getAccessibleChildFromContext"), release: dll.NewProc("releaseJavaObject")}
	for _, p := range []*windows.LazyProc{b.run, b.isJava, b.fromHWND, b.info, b.child, b.release} {
		if err := p.Find(); err != nil {
			return err
		}
	}
	b.run.Call()
	pump(1500 * time.Millisecond)

	wins := javaWindows(b)
	if len(wins) == 0 {
		return errors.New("no Java window found: is the OPERA client open, and is the Access Bridge switched on?")
	}
	fmt.Fprintln(w, "Java windows:")
	for _, win := range wins {
		fmt.Fprintf(w, "  %#x %q\n", win.Handle, win.Title)
	}
	if o.Title == "" {
		return nil
	}
	for _, win := range wins {
		if !strings.Contains(strings.ToLower(win.Title), strings.ToLower(o.Title)) {
			continue
		}
		var vm int32
		var ac uint64
		ok, _, _ := b.fromHWND.Call(win.Handle, uintptr(unsafe.Pointer(&vm)), uintptr(unsafe.Pointer(&ac)))
		if ok == 0 {
			return fmt.Errorf("no accessible context for window %q", win.Title)
		}
		fmt.Fprintf(w, "\nTree of %q (look only, nothing typed or clicked):\n", win.Title)
		count := 0
		walk(b, w, vm, ac, 0, o, &count)
		if count >= o.MaxNodes {
			fmt.Fprintf(w, "... stopped at %d elements (--max)\n", o.MaxNodes)
		}
		return nil
	}
	return fmt.Errorf("no Java window title contains %q", o.Title)
}

func walk(b bridge, w io.Writer, vm int32, ac uint64, depth int, o Options, count *int) {
	if *count >= o.MaxNodes {
		return
	}
	var info accessibleContextInfo
	ok, _, _ := b.info.Call(args(one(uintptr(vm)), obj(ac), one(uintptr(unsafe.Pointer(&info))))...)
	if ok == 0 {
		return
	}
	*count++
	Print(w, Node{Depth: depth, Role: windows.UTF16ToString(info.RoleEnUS[:]), Name: windows.UTF16ToString(info.Name[:]),
		Description: windows.UTF16ToString(info.Description[:]), States: windows.UTF16ToString(info.StatesEnUS[:]),
		X: info.X, Y: info.Y, Width: info.Width, Height: info.Height, Children: info.ChildrenCount,
		Actionable: info.AccessibleAction != 0, HasText: info.AccessibleText != 0})
	if depth >= o.MaxDepth {
		return
	}
	for i := int32(0); i < info.ChildrenCount && *count < o.MaxNodes; i++ {
		r1, r2, _ := b.child.Call(args(one(uintptr(vm)), obj(ac), one(uintptr(i)))...)
		c := objResult(r1, r2)
		if c == 0 {
			continue
		}
		walk(b, w, vm, c, depth+1, o, count)
		b.release.Call(args(one(uintptr(vm)), obj(c))...)
	}
}

// javaWindows lists the windows (top level and their children) the bridge says are Java.
func javaWindows(b bridge) []Window {
	var out []Window
	seen := map[uintptr]bool{}
	check := func(h windows.HWND) {
		if seen[uintptr(h)] {
			return
		}
		seen[uintptr(h)] = true
		if r, _, _ := b.isJava.Call(uintptr(h)); r != 0 {
			out = append(out, Window{Handle: uintptr(h), Title: windowText(h)})
		}
	}
	childCB := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		check(h)
		return 1
	})
	topCB := windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
		if !windows.IsWindowVisible(h) {
			return 1
		}
		check(h)
		windows.EnumChildWindows(h, childCB, nil)
		return 1
	})
	windows.EnumWindows(topCB, nil)
	return out
}

func windowText(h windows.HWND) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTxt.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

// pump dispatches window messages for a while, so the bridge can meet the Java VMs.
func pump(d time.Duration) {
	var m msg
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		for {
			r, _, _ := procPeekMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1) // PM_REMOVE
			if r == 0 {
				break
			}
			procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
		}
		time.Sleep(10 * time.Millisecond)
	}
}
