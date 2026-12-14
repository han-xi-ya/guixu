package quickwheel

import (
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestReleaseBeforeWheelCreation(t *testing.T) {
	g := triggerGesture{dx: 4, dy: 4}
	now := time.Unix(1, 0)
	origin, release := triggerPoint{-900, 70}, triggerPoint{-850, 110}
	g.input(triggerDown, origin, now)
	if !g.fire(now.Add(triggerHold)) {
		t.Fatal("hold did not activate")
	}
	s := &wheelStroke{}
	g.stroke = s
	g.input(triggerMove, release, now.Add(triggerHold))
	if s.msg != wheelStrokeMove || s.last != release {
		t.Fatal("flick did not update hover")
	}
	// 已唤出轮盘的手势：up 必须被吞（宿主收不到完整右键 → 桌面不弹
	// 上下文菜单盖轮盘）；轮盘侧的位置交接走合成 wheelStrokeUp，不受影响。
	if !g.input(triggerUp, release, now.Add(triggerHold)) {
		t.Fatal("fired gesture must consume the release")
	}
	g.input(triggerMove, origin, now.Add(time.Second))
	g.input(triggerUp, origin, now.Add(time.Second))
	if s.msg != wheelStrokeUp || s.last != release {
		t.Fatal("late popup lost original release position")
	}
	// A null HWND posts to this thread's queue, allowing the actual handoff
	// to be exercised without displaying a window or synthesizing clicks.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var m triggerMessage
	next := func() bool {
		got, _, _ := triggerPeek.Call(uintptr(unsafe.Pointer(&m)), 0, wheelStrokeMove, wheelStrokeUp, 1)
		return got != 0
	}
	if next() {
		t.Fatal("unexpected pending wheel message")
	}
	target := &wheelTarget{x: -960, y: 10, size: 280}
	s.attach(target)
	defer s.detach(target)
	if !next() || uintptr(m.message) != wheelStrokeUp || int16(m.lParam) != 110 || int16(m.lParam>>16) != 100 || next() {
		t.Fatal("late wheel did not receive exactly one client-coordinate release")
	}
}

func TestTriggerGestures(t *testing.T) {
	start := time.Unix(1, 0)
	p := triggerPoint{-100, 50}
	type event struct {
		msg uintptr
		pt  triggerPoint
	}
	for _, tc := range []struct {
		name     string
		events   []event
		wantFire bool
	}{
		{"short click", []event{{triggerUp, p}}, false},
		{"drag then return", []event{{triggerMove, triggerPoint{-104, 50}}, {triggerMove, p}}, false},
		{"right wheel", []event{{0x020a, p}}, false},
		{"stationary with jitter", []event{{triggerMove, triggerPoint{-99, 52}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := triggerGesture{dx: 4, dy: 4}
			if g.input(triggerDown, p, start) {
				t.Fatal("native right down swallowed")
			}
			for _, e := range tc.events {
				if g.input(e.msg, e.pt, start) {
					t.Fatal("native click or drag swallowed")
				}
			}
			if g.fire(start.Add(triggerHold-time.Millisecond)) || g.fire(start.Add(triggerHold)) != tc.wantFire || g.fire(start.Add(time.Second)) {
				t.Fatal("incorrect hold timing or repeated activation")
			}
			// 手势已消费的右键必须吞掉 up（否则桌面弹上下文菜单盖轮盘）；
			// 没唤出轮盘时 up 必须放行（普通右键不受影响）。
			if got := g.input(triggerUp, p, start); got != tc.wantFire {
				t.Fatalf("release consumed=%v, want %v", got, tc.wantFire)
			}
			if g.input(triggerUp, p, start) {
				t.Fatal("second release must pass through")
			}
		})
	}
}

func TestTriggerStopAndRestart(t *testing.T) {
	show := func(int, int) {}
	for range 2 {
		stop, err := Start(show)
		if err != nil {
			t.Fatal(err)
		}
		if duplicate, err := Start(show); err == nil {
			duplicate()
			stop()
			t.Fatal("duplicate hook accepted")
		}
		done := make(chan struct{})
		go func() {
			stop()
			stop()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("idle hook did not stop")
		}
	}
}
