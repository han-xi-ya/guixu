package traymenu

import (
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestRowAt(t *testing.T) {
	st := &menuState{scale: 1, items: []Item{{Label: "a"}, {Sep: true}, {Label: "b"}}}
	if got := st.rowAt(20, 15); got != 0 {
		t.Fatalf("第一行应命中 0，得 %d", got)
	}
	if got := st.rowAt(20, 45); got != -1 {
		t.Fatalf("分隔行不该命中，得 %d", got)
	}
	if got := st.rowAt(20, 75); got != 2 {
		t.Fatalf("第三行应命中 2，得 %d", got)
	}
	if got := st.rowAt(20, 9999); got != -1 {
		t.Fatalf("越界应 -1，得 %d", got)
	}
}

func TestIconDIB(t *testing.T) {
	const side = 8
	pix := make([]byte, side*side*4)
	for i := range pix {
		pix[i] = 255
	}
	hb := iconDIB(Item{Icon: pix, IconW: side, IconH: side, IconStride: side * 4}, 16)
	if hb == 0 {
		t.Fatal("DIB 生成失败")
	}
	pDeleteObject.Call(hb)
	if hb := iconDIB(Item{}, 16); hb != 0 {
		t.Fatal("空图标应给 0")
	}
}

func waitMenu(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("菜单关闭等待超时")
	}
}

func TestMenuActionRunsAfterCleanupAndCanClose(t *testing.T) {
	var m menuManager
	var cleaned atomic.Bool
	var observedCleanup atomic.Bool
	called := make(chan struct{})
	if !m.show(func(s *menuRun) func() {
		defer cleaned.Store(true) // 模拟 DestroyWindow / GDI 的 run defer 链
		return func() {
			observedCleanup.Store(cleaned.Load())
			m.close() // 退出菜单项不能等待自己的未完成消息线程
			close(called)
		}
	}) {
		t.Fatal("首个菜单被拒绝")
	}
	waitMenu(t, called)
	if !observedCleanup.Load() {
		t.Fatal("退出项早于原生菜单资源清理")
	}
	if m.show(func(*menuRun) func() { return nil }) {
		t.Fatal("退出回调执行后仍接受新菜单")
	}
}

func TestMenuCloseDuringCreationJoinsAllWaiters(t *testing.T) {
	var m menuManager
	created := make(chan *menuRun, 1)
	release := make(chan struct{})
	var published atomic.Bool
	m.show(func(s *menuRun) func() {
		created <- s
		<-s.stop // 还没发布 HWND 时，退出也必须能通知创建线程。
		published.Store(s.publishWindow(1))
		<-release // 原生拆除完成前 Close 不许返回。
		return nil
	})
	s := <-created
	first, second := make(chan struct{}), make(chan struct{})
	go func() { m.close(); close(first) }()
	waitMenu(t, s.stop)
	go func() { m.close(); close(second) }()
	if m.show(func(*menuRun) func() { return nil }) {
		t.Error("关闭期间接受了新菜单")
	}
	select {
	case <-first:
		t.Error("Close 在原生清理完成前返回")
	default:
	}
	close(release)
	waitMenu(t, first)
	waitMenu(t, second)
	if published.Load() {
		t.Fatal("关闭期间创建的窗口仍被发布显示")
	}
	m.close() // 幂等：不能再关 stop/done 导致 panic。
}

func TestMenuCreationFailureReleasesTheSlot(t *testing.T) {
	var m menuManager
	created := make(chan *menuRun, 1)
	m.show(func(s *menuRun) func() {
		created <- s
		return nil // CreateWindowEx 失败，也要释放 active 和线程绑定。
	})
	waitMenu(t, (<-created).done)
	if !m.show(func(s *menuRun) func() {
		created <- s
		return nil
	}) {
		t.Fatal("创建失败后不能再次打开菜单")
	}
	waitMenu(t, (<-created).done)
	m.close()
}

func TestPaintStructMatchesWin32ABI(t *testing.T) {
	var ps paintStruct
	ptr := unsafe.Sizeof(uintptr(0))
	wantSize := uintptr(64)
	if ptr == 8 {
		wantSize = 72
	}
	if got := unsafe.Sizeof(ps); got != wantSize {
		t.Fatalf("PAINTSTRUCT size=%d, want %d; BeginPaint would corrupt adjacent memory", got, wantSize)
	}
	if got := unsafe.Offsetof(ps.rcPaint); got != ptr+4 {
		t.Fatalf("PAINTSTRUCT.rcPaint offset=%d, want %d", got, ptr+4)
	}
	if got := unsafe.Offsetof(ps.reserved); got != ptr+28 {
		t.Fatalf("PAINTSTRUCT.rgbReserved offset=%d, want %d", got, ptr+28)
	}
}
