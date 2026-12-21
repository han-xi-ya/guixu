//go:build windows

package quickwheel

import (
	"math"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"guixu/internal/platform/windows/msgwin"
)

func TestPopupNativeWindow(t *testing.T) {
	for _, tc := range []struct {
		name      string
		msg, w, l uintptr
		want      int
	}{
		{"click east", 0x0202, 0, 220 | 140<<16, 1},
		{"empty center", 0x0202, 0, 140 | 140<<16, -1},
		{"hover group then click child", 0x0202, 0, 0, 4},
		{"Escape collapses pinned cap", 0x0202, 0, 0, -1},
		{"click beyond cap", 0x0202, 0, 0, -1},
		{"release then west", 0x0202, 0, 60 | 140<<16, 3},
		{"Escape", 0x0100, 27, 0, -1},
		{"focus lost", 8, 0, 0, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			dpi := popUser.NewProc("SetThreadDpiAwarenessContext")
			if dpi.Find() == nil {
				old, _, _ := dpi.Call(^uintptr(3))
				defer dpi.Call(old)
			}
			selected := make(chan int, 4)
			items := make([]Item, 4)
			for i, label := range []string{"North", "East", "South", "West"} {
				items[i] = Item{Label: label, Run: func() { selected <- i }}
			}
			if tc.want == 4 || tc.name == "Escape collapses pinned cap" || tc.name == "click beyond cap" {
				items[0].Children = []Item{{Label: "Child", Run: func() { selected <- 4 }}}
			}
			done := make(chan error, 1)
			go func() { done <- Show(-30000, -30000, items) }()
			h := msgwin.WaitForClass("Guixu.QuickWheel.Popup", uint32(os.Getpid()), 3*time.Second)
			if h == 0 {
				select {
				case err := <-done:
					t.Fatalf("Show ended before display: %v", err)
				default:
					t.Fatal("popup not found")
				}
			}
			defer msgwin.Post(h, 0x10, 0)
			// Wait for initialization: FindWindow can see a not-yet-visible HWND.
			deadline := time.Now().Add(2 * time.Second)
			for {
				v, _, _ := popUser.NewProc("IsWindowVisible").Call(h)
				if v != 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("popup not visible")
				}
				time.Sleep(5 * time.Millisecond)
			}
			rgn, _, _ := popGDI.NewProc("CreateRectRgn").Call(0, 0, 0, 0)
			defer popGDI.NewProc("DeleteObject").Call(rgn)
			if handled, _, _ := popUser.NewProc("SendMessageW").Call(h, 0x0020, h, 1); handled != 1 {
				t.Fatal("wheel did not select its client cursor")
			}
			if kind, _, _ := popUser.NewProc("GetWindowRgn").Call(h, rgn); kind != 3 {
				t.Fatalf("window region kind %d, want curved region", kind)
			}
			var bounds popRect
			ok, _, _ := popUser.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&bounds)))
			mon, _, _ := popUser.NewProc("MonitorFromWindow").Call(h, 0)
			var info struct {
				size          uint32
				monitor, work popRect
				flags         uint32
			}
			info.size = uint32(unsafe.Sizeof(info))
			got, _, _ := popUser.NewProc("GetMonitorInfoW").Call(mon, uintptr(unsafe.Pointer(&info)))
			if ok == 0 || got == 0 || bounds.left < info.work.left || bounds.top < info.work.top || bounds.right > info.work.right || bounds.bottom > info.work.bottom {
				t.Fatalf("window %+v not in work area %+v", bounds, info.work)
			}
			if tc.name == "release then west" {
				popUser.NewProc("SendMessageW").Call(h, wheelStrokeUp, 0, 0)
				select {
				case <-done:
					t.Fatal("right-up dismissed wheel")
				default:
				}
			}
			if tc.msg == 0x0202 {
				r := uintptr(bounds.right-bounds.left) / 2
				x, y := r, r
				if tc.want == 1 {
					x += r / 2
				}
				if tc.want == 3 {
					x -= r / 2
				}
				if tc.want == 4 {
					// Hover halfway through the first wedge, then click the cap.
					popUser.NewProc("SendMessageW").Call(h, 0x0200, 0, (r+r/3)|(r-r/3)<<16)
					time.Sleep(220 * time.Millisecond)
					x, y = r+r*57/100, r-r*57/100
				}
				if tc.name == "Escape collapses pinned cap" || tc.name == "click beyond cap" {
					popUser.NewProc("SendMessageW").Call(h, 0x0202, 0, (r+r/3)|(r-r/3)<<16)
					if tc.name == "Escape collapses pinned cap" {
						popUser.NewProc("SendMessageW").Call(h, 0x0100, 27, 0)
						if alive, _, _ := popUser.NewProc("IsWindow").Call(h); alive == 0 {
							t.Fatal("first Escape closed the popup instead of the child ring")
						}
						x, y = r+r*57/100, r-r*57/100
					} else {
						x, y = r+r*69/100, r-r*69/100
					}
				}
				tc.l = x | y<<16
			}
			popUser.NewProc("PostMessageW").Call(h, tc.msg, tc.w, tc.l)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("window did not close")
			}
			if tc.want >= 0 {
				select {
				case i := <-selected:
					if i != tc.want {
						t.Fatalf("selected %d, want %d", i, tc.want)
					}
				case <-time.After(time.Second):
					t.Fatal("action did not run")
				}
			} else {
				select {
				case i := <-selected:
					t.Fatalf("dismissal selected %d", i)
				default:
				}
			}
		})
	}
}

// 悬空命中回归（机主实测"移动到分组先弹出瞬间收回"）：展开态下
// 父瓣、冷隙、子环必须一路有归属，只有越过 251 才判取消。
func TestFloatingHitKeepsParentAcrossGap(t *testing.T) {
	p := &popup{size: 512, open: 3}
	p.items = make([]Item, 6)
	p.items[2].Children = make([]Item, 4)
	mid := (2 + 0.5) * 2 * math.Pi / 6
	at := func(r float64) (int, int) {
		return int(math.Round(256 + r*math.Sin(mid))), int(math.Round(256 - r*math.Cos(mid)))
	}
	for _, tc := range []struct {
		name  string
		r     float64
		main  int
		child int
	}{
		{"父瓣", 120, 3, 0}, {"冷隙", 167, 3, 0}, {"子环", 210, 3, 3},
	} {
		x, y := at(tc.r)
		m, c, cancel := p.hit(x, y)
		if m != tc.main || c != tc.child || cancel {
			t.Errorf("%s: hit(%d,%d)=(%d,%d,%v), want (%d,%d,false)", tc.name, x, y, m, c, cancel, tc.main, tc.child)
		}
	}
	x, y := at(252)
	if _, _, cancel := p.hit(x, y); !cancel {
		t.Error("越过 251 应判取消")
	}
}

// 满员分组子环张开时，悬停主环上的另一组必须切过去；只有子环与主环之间的
// 过渡缝才沿用“宽帽盖住邻格不收起”的旧保护。
func TestMoveSwitchesGroupDespiteWideChildCaps(t *testing.T) {
	cleanup := func() {
		for _, id := range []uintptr{releaseTimer, animTimer, hoverTimer, 1, 2, 3, 4, 5, 6, 7, 8} {
			popUser.NewProc("KillTimer").Call(0, id)
		}
	}
	defer cleanup()
	items := make([]Item, 4)
	for i := range items {
		items[i].Children = make([]Item, 16)
	}
	p := popup{size: 512, items: items, open: 1, entered: 1}
	p.move(0, 256+120, 256) // 东侧主环扇区（第 2 组）
	if p.entered != 2 || p.pending != 2 {
		t.Fatalf("主环悬停未切组：entered=%d pending=%d，要 2/2", p.entered, p.pending)
	}
	if p.hover != 2 || p.childHover != 0 {
		t.Fatalf("悬停高亮不对：hover=%d childHover=%d，要 2/0", p.hover, p.childHover)
	}
	gap := popup{size: 512, items: items, open: 1, entered: 1}
	gap.move(0, 256+165, 256) // 主环与子环之间的过渡缝
	if gap.entered != 1 {
		t.Fatalf("过渡缝不应切走展开的分组：entered=%d，要 1", gap.entered)
	}
}

func TestWideCapHitAcrossNorth(t *testing.T) {
	p := popup{size: 512, items: make([]Item, 8), open: 1}
	p.items[0].Children = make([]Item, 8)
	for _, tc := range []struct {
		x, y         int
		group, child int
		cancel       bool
	}{
		{140, 90, 1, 2, false},  // child overhangs the neighboring main wedge
		{256, 256, 0, 0, false}, // hub
		{256, 6, 0, 0, false},   // 子环外缘与取消线之间的缓冲
		{256, 4, 0, 0, true},
		{256, 460, 0, 0, false}, // same radius as a child, outside its arc
	} {
		main, child, cancel := p.hit(tc.x, tc.y)
		if main != tc.group || child != tc.child || cancel != tc.cancel {
			t.Errorf("hit(%d,%d) = (%d,%d,%t), want (%d,%d,%t)", tc.x, tc.y, main, child, cancel, tc.group, tc.child, tc.cancel)
		}
	}
}

// The top-level popup owns a native message thread independently of the main UI.
// Closing it must wait for COM, GDI and thread cleanup before Show returns.
func TestClosePopupTerminatesLoop(t *testing.T) {
	// 前序用例若留了尾巴，先等它散尽（最多 1s）。
	for i := 0; i < 200 && activeWheel.Load() != nil; i++ {
		ClosePopup()
		time.Sleep(5 * time.Millisecond)
	}
	if activeWheel.Load() != nil {
		t.Fatal("ClosePopup 收不掉残留弹窗")
	}
	items := []Item{{Label: "A"}, {Label: "B"}}
	done := make(chan error, 1)
	go func() { done <- Show(-30000, -30000, items) }()
	deadline := time.Now().Add(3 * time.Second)
	for activeWheel.Load() == nil {
		select {
		case err := <-done:
			t.Fatalf("弹窗提前结束：%v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("弹窗未登记进 activeWheel")
		}
		time.Sleep(5 * time.Millisecond)
	}
	ClosePopup()
	if activeWheel.Load() != nil {
		t.Fatal("ClosePopup 后 activeWheel 仍非空")
	}
	select {
	case <-done: // 消息线程已退出，Show 返回
	case <-time.After(3 * time.Second):
		t.Fatal("弹窗消息线程未随 ClosePopup 收工")
	}
}

// 轮盘开着时再按右键（机主实测"微卡"）：钩子吞掉物理事件后交还的一对注入
// 右键会落到这个持捕获的弹窗。弹窗必须把它们吞净——既不销毁窗口，也不让
// DefWindowProc 在 WM_RBUTTONUP 里 ReleaseCapture 拆掉悬停跟踪的鼠标捕获。
func TestPopupSwallowsSecondRightClick(t *testing.T) {
	items := []Item{{Label: "A"}, {Label: "B"}}
	done := make(chan error, 1)
	go func() { done <- Show(-30000, -30000, items) }()
	// 同步收尾：关弹窗并等它的消息线程真正退干净，否则残留会污染后续用例
	// （TestClosePopupDuringCreation 依赖 popSessions 起始为空）。
	t.Cleanup(func() {
		ClosePopup()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("popup thread did not finish after ClosePopup")
		}
	})
	h := msgwin.WaitForClass("Guixu.QuickWheel.Popup", uint32(os.Getpid()), 3*time.Second)
	if h == 0 {
		t.Fatal("popup not found")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if v, _, _ := popUser.NewProc("IsWindowVisible").Call(h); v != 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("popup not visible")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// SendMessage 同步处理：返回即弹窗线程已跑完这条消息。右键对被弹窗吞掉，
	// 既不销毁窗口、也不关闭（关闭只认左键/Esc/失焦）。
	popUser.NewProc("SendMessageW").Call(h, 0x0204, 0, 140|140<<16) // WM_RBUTTONDOWN
	popUser.NewProc("SendMessageW").Call(h, 0x0205, 0, 140|140<<16) // WM_RBUTTONUP
	if alive, _, _ := popUser.NewProc("IsWindow").Call(h); alive == 0 {
		t.Fatal("a second right click destroyed the popup")
	}
	select {
	case err := <-done:
		t.Fatalf("second right click closed the popup: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestClosePopupDuringCreation(t *testing.T) {
	finished := make(chan error, 1)
	go func() { finished <- Show(-30000, -30000, []Item{{Label: "A"}}) }()
	deadline := time.Now().Add(time.Second)
	found := false
	for !found && time.Now().Before(deadline) {
		popSessions.Range(func(_, _ any) bool { found = true; return false })
		if !found {
			time.Sleep(time.Millisecond)
		}
	}
	if !found {
		t.Fatal("starting popup was not registered for shutdown")
	}
	ClosePopup()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("popup creation survived shutdown")
	}
	if activeWheel.Load() != nil {
		t.Fatal("shutdown left a visible popup")
	}
}
