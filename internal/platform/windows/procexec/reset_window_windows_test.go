package procexec

import (
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"guixu/internal/platform/windows/procinfo"
)

// Use only a hidden STATIC window owned by the test process, never a tray or Explorer window.
func TestResetQueuesHotkeyOnOwnedWindow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dll := windows.NewLazySystemDLL("user32.dll")
	class, err := windows.UTF16PtrFromString("STATIC")
	if err != nil {
		t.Fatal(err)
	}
	h, _, err := dll.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), 0, 0x80000000, 0, 0, 0, 0, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer dll.NewProc("DestroyWindow").Call(h)
	p, err := procinfo.Query(uint32(os.Getpid()))
	if err != nil {
		t.Fatal(err)
	}
	const key = 7
	if err := PostResetVerified(*p, "STATIC", key); err != nil {
		t.Fatal(err)
	}
	var msg struct {
		window         uintptr
		message        uint32
		wparam, lparam uintptr
		time           uint32
		x, y           int32
		private        uint32
	}
	ok, _, _ := dll.NewProc("PeekMessageW").Call(uintptr(unsafe.Pointer(&msg)), h, 0x0312, 0x0312, 1)
	if ok == 0 || msg.window != h || msg.wparam != key {
		t.Fatalf("expected reset hotkey %d on fixture, got %+v", key, msg)
	}
}
