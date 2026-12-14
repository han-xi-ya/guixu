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
	type inj struct {
		msg uintptr
		pt  triggerPoint
	}
	var got []inj
	p := triggerPoint{-900, 70}
	start := time.Unix(1, 0)
	type event struct {
		msg uintptr
		pt  triggerPoint
	}
	for _, tc := range []struct {
		name       string
		events     []event
		wantFire   bool
		wantInject []inj // 手势结束前累计交还
		wantUp     bool  // 最终 up 是否被吞
	}{
		{"short click", []event{}, false, []inj{{triggerDown, p}, {triggerUp, p}}, true},
		{"drag then return", []event{{triggerMove, triggerPoint{-904, 74}}}, false, []inj{{triggerDown, p}, {triggerUp, triggerPoint{-904, 74}}}, true},
		{"right wheel", []event{{0x020a, p}}, false, []inj{{triggerDown, p}, {triggerUp, triggerPoint{-904, 74}}}, true},
		{"stationary with jitter", []event{{triggerMove, triggerPoint{-901, 72}}}, true, []inj{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got = nil
			g := triggerGesture{dx: 4, dy: 4, replay: func(e replayEvent) { got = append(got, inj{e.msg, e.point}) }}
			if !g.input(triggerDown, p, start) {
				t.Fatal("right down must be taken over")
			}
			for _, e := range tc.events {
				if g.input(e.msg, e.pt, start) {
					t.Fatal("non-button event must pass through")
				}
			}
			if tc.name == "short click" {
				// 松手早于长按阈值：不构成手势。
				if up := g.input(triggerUp, p, start.Add(100*time.Millisecond)); !up {
					t.Fatal("taken-over release must be consumed")
				}
				if g.fire(start.Add(triggerHold)) {
					t.Fatal("late hold must not fire after release")
				}
			} else if tc.name == "drag then return" || tc.name == "right wheel" {
				// Both edges must use the ordered replay queue, so a quick
				// release cannot overtake the drag's pending synthetic down.
				if up := g.input(triggerUp, triggerPoint{-904, 74}, start.Add(100*time.Millisecond)); !up {
					t.Fatal("drag release bypassed the ordered replay")
				}
				if g.fire(start.Add(triggerHold)) {
					t.Fatal("drag must not fire hold")
				}
			} else {
				if !g.fire(start.Add(triggerHold)) {
					t.Fatal("stationary hold must fire")
				}
				g.stroke = &wheelStroke{}
				if up := g.input(triggerUp, p, start.Add(triggerHold)); !up {
					t.Fatal("fired gesture must consume the release")
				}
			}
			if len(got) != len(tc.wantInject) {
				t.Fatalf("交还序列长度 %d ≠ %d：%+v", len(got), len(tc.wantInject), got)
			}
			for i, w := range tc.wantInject {
				if got[i].msg != w.msg || got[i].pt != w.pt {
					t.Fatalf("交还[%d] %+v ≠ %+v", i, got[i], w)
				}
			}
			// 交还之后再来 up：一律放行（不再有接管状态）。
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

func TestLeftButtonDoesNotArmWheel(t *testing.T) {
	g := triggerGesture{dx: 4, dy: 4}
	now := time.Now()
	for _, msg := range []uintptr{0x0201, triggerMove, 0x0202} {
		if g.input(msg, triggerPoint{}, now) {
			t.Fatal("left click was consumed")
		}
	}
	if g.fire(now.Add(triggerHold)) {
		t.Fatal("left click armed a wheel")
	}
}
