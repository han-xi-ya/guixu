package quickwheel

import "unsafe"

// Win32 INPUT_MOUSE on amd64: type + alignment + MOUSEINPUT union (40 bytes).
type nativeMouseInput struct {
	typ, pad                        uint32
	x, y                            int32
	data, flags, timestamp, padding uint32
	extra                           uintptr
}

func encodeMouse(e replayEvent, vx, vy, width, height int32) nativeMouseInput {
	in := nativeMouseInput{extra: injectTag}
	switch e.msg {
	case triggerMove:
		in.flags = 0x8000 | 0x4000 | 1 // ABSOLUTE | VIRTUALDESK | MOVE
		in.x = int32(max(0, min(65535, (int64(e.point.x)-int64(vx))*65535/(int64(width)-1))))
		in.y = int32(max(0, min(65535, (int64(e.point.y)-int64(vy))*65535/(int64(height)-1))))
	case 0x0201:
		in.flags |= 2 // LEFTDOWN
	case 0x0202:
		in.flags |= 4 // LEFTUP
	case triggerDown:
		in.flags |= 8 // RIGHTDOWN; 2 is LEFTDOWN
	case triggerUp:
		in.flags |= 16 // RIGHTUP; 4 is LEFTUP
	case 0x0207:
		in.flags |= 0x20 // MIDDLEDOWN
	case 0x0208:
		in.flags |= 0x40 // MIDDLEUP
	case 0x020b, 0x020c:
		in.flags |= 0x80 // XDOWN
		if e.msg == 0x020c {
			in.flags = in.flags&^0x80 | 0x100 // XUP
		}
		in.data = e.data >> 16
	case 0x020a, 0x020e:
		in.flags |= 0x800 // WHEEL
		if e.msg == 0x020e {
			in.flags = in.flags&^0x800 | 0x1000 // HWHEEL
		}
		in.data = uint32(int32(int16(e.data >> 16)))
	}
	return in
}

// Only the replay worker calls SendInput; never a low-level hook callback.
func injectMouse(e replayEvent) bool {
	var in nativeMouseInput
	if e.msg == triggerMove {
		vx, _, _ := triggerMetric.Call(76)
		vy, _, _ := triggerMetric.Call(77)
		vw, _, _ := triggerMetric.Call(78)
		vh, _, _ := triggerMetric.Call(79)
		if int32(vw) < 2 || int32(vh) < 2 {
			injectFail.Add(1)
			return false
		}
		in = encodeMouse(e, int32(vx), int32(vy), int32(vw), int32(vh))
	} else {
		// Button and wheel replay must not relocate the real pointer.
		in = encodeMouse(e, 0, 0, 0, 0)
	}
	r, _, _ := triggerSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
	if r != 1 {
		injectFail.Add(1)
	} else {
		diagInjects.Add(1)
	}
	return r == 1
}
