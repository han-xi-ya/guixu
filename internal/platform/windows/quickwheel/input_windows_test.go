package quickwheel

import (
	"testing"
	"unsafe"
)

func TestMouseReplayWin32Encoding(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		msg                   uintptr
		data, flags, wantData uint32
	}{
		{"right down", triggerDown, 0, 8, 0},
		{"right up", triggerUp, 0, 16, 0},
		{"move", triggerMove, 0, 0xc001, 0},
		{"left down in chord", 0x0201, 0, 2, 0},
		{"left up in chord", 0x0202, 0, 4, 0},
		{"middle down", 0x0207, 0, 0x20, 0},
		{"middle up", 0x0208, 0, 0x40, 0},
		{"X down", 0x020b, 2 << 16, 0x80, 2},
		{"X up", 0x020c, 2 << 16, 0x100, 2},
		{"wheel", 0x020a, 0xff88 << 16, 0x800, 0xffffff88},
		{"horizontal wheel", 0x020e, 120 << 16, 0x1000, 120},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := encodeMouse(replayEvent{tc.msg, triggerPoint{-1920, -1080}, tc.data}, -1920, -1080, 3840, 2160)
			if in.flags != tc.flags || in.data != tc.wantData || in.extra != injectTag || in.typ != 0 {
				t.Fatalf("invalid Win32 replay: %+v", in)
			}
			if in.x != 0 || in.y != 0 {
				t.Fatalf("negative virtual-desktop origin shifted: %d,%d", in.x, in.y)
			}
			if unsafe.Sizeof(in) != 40 || unsafe.Offsetof(in.extra) != 32 {
				t.Fatal("INPUT_MOUSE does not match Win32 amd64 ABI")
			}
		})
	}
	in := encodeMouse(replayEvent{msg: triggerMove, point: triggerPoint{1919, 1079}}, -1920, -1080, 3840, 2160)
	if in.x != 65535 || in.y != 65535 {
		t.Fatalf("virtual-desktop far edge shifted: %d,%d", in.x, in.y)
	}
}
