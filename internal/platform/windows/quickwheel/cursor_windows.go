package quickwheel

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var getCursorPos = windows.NewLazySystemDLL("user32.dll").NewProc("GetPhysicalCursorPos")

// CursorPos returns the physical cursor position in screen pixels.
// ok is false when the system call fails (the caller must not invent a position).
func CursorPos() (x, y int, ok bool) {
	var p struct{ X, Y int32 }
	if r, _, _ := getCursorPos.Call(uintptr(unsafe.Pointer(&p))); r != 0 {
		return int(p.X), int(p.Y), true
	}
	return 0, 0, false
}
