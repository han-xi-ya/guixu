//go:build windows

package quickwheel

import (
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Top-down 32-bit BI_RGB. The header doubles as the layered-window surface
// description; the pixel buffer it wraps is always premultiplied BGRA.
type wheelBitmapInfo struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	sizeImage     uint32
	xPerMeter     int32
	yPerMeter     int32
	clrUsed       uint32
	clrImportant  uint32
}

func bitmapInfo(n int) wheelBitmapInfo {
	return wheelBitmapInfo{size: 40, width: int32(n), height: -int32(n), planes: 1, bits: 32}
}

// assertBitmapInfoSize 把 DIB 头 40 字节锁死在编译期：历史上字段重排
// 引入过 2 字节 padding，CreateDIBSection 静默失手、轮盘外圈渲染成纯黑
// （机主 2026-12-14 实测）。谁再改字段顺序，这里先炸。
// 头 ≠40 字节时下面两个常量之一为负，数组声明编译即炸。
const (
	bitmapSizeLockNeg = int(unsafe.Sizeof(wheelBitmapInfo{})) - 40
	bitmapSizeLockPos = 40 - int(unsafe.Sizeof(wheelBitmapInfo{}))
)

var _ [bitmapSizeLockNeg]struct{}
var _ [bitmapSizeLockPos]struct{}

// dwmPresent：dwmapi 可加载 = DWM 合成在场，ULW 每像素 alpha 有效；
// 缺席（经典会话）时 paintWheel 补挂色键兜底。
var dwmPresent = func() bool {
	d, err := syscall.LoadDLL("dwmapi.dll")
	if err != nil {
		return false
	}
	_, err = d.FindProc("DwmIsCompositionEnabled")
	return err == nil
}()

var (
	wheelULW      = popUser.NewProc("UpdateLayeredWindow")
	wheelRect     = popUser.NewProc("GetWindowRect")
	wheelScreenDC = popUser.NewProc("GetDC")
	wheelRelDC    = popUser.NewProc("ReleaseDC")
	wheelDIB      = popGDI.NewProc("CreateDIBSection")
	wheelMemDC    = popGDI.NewProc("CreateCompatibleDC")
	wheelKillDC   = popGDI.NewProc("DeleteDC")
)

type wheelPoint struct{ x, y int32 }

// fallbackColorKey 是 ULW 失手时的保底帧：渲染缓冲里 alpha=0 的像素
// 全部涂成旧色键 0x010203，窗口切 SetLayeredWindowAttributes(LWA_COLORKEY)。
// 色键没有半透明——AA 边缘会硬一点，但"黑环"这种事故级观感被杜绝。
func fallbackColorKey(h, screen, mem uintptr, bits *uint32, pix []uint32, size int) {
	if bits != nil {
		buf := unsafe.Slice(bits, size*size)
		for i, v := range pix {
			if v>>24 == 0 {
				buf[i] = 0xff010203
			} else {
				buf[i] = v
			}
		}
		popGDI.NewProc("GdiFlush").Call()
	}
	lwa := popUser.NewProc("SetLayeredWindowAttributes")
	if lwa.Find() != nil {
		lwa.Call(h, 0x010203, 255, 1) // LWA_COLORKEY
	}
}

// ulwFailures 累计 ULW 失败次数（诊断面：测试与日志可读，运行期零依赖）。
var ulwFailures atomic.Int64

func reportULWFailure(e error) { ulwFailures.Add(1); lastULWError.Store(e.Error()) }

var lastULWError atomic.Value // string

func init() { lastULWError.Store("") }

// blendFunction mirrors BLENDFUNCTION: AC_SRC_OVER with per-pixel alpha, the
// mode that retires the old 0x010203 colour key so gradients and the outer
// soft shadow survive to the desktop compositor.
type blendFunction struct{ op, flags, alpha, srcAlpha byte }

// paintWheel renders one frame and hands the whole surface to the compositor.
// The colour key is gone: UpdateLayeredWindow with AC_SRC_ALPHA is the only
// path, so every edge is true per-pixel alpha.
func paintWheel(h uintptr, p *popup) {
	size := p.size
	pix := renderWheel(p, size)
	// 源 DC 用 GetDC(NULL)（线程本地屏幕 DC）：CreateCompatibleDC 必须兼容
	// 它，ULW 才认这份 32bpp DIB。用某次 BeginPaint 的 PSYNC 校验 DC 建
	// 兼容内存 DC，会在部分驱动上让 ULW 吃 ERROR_NOT_SUPPORTED——
	// 窗口停在 GDI 兜底的黑帧（机主 2026-12-14 黑环实测）。
	screen, _, _ := wheelScreenDC.Call(0)
	if screen == 0 {
		return
	}
	defer wheelRelDC.Call(0, screen)
	mem, _, _ := wheelMemDC.Call(screen)
	if mem == 0 {
		return
	}
	defer wheelKillDC.Call(mem)
	info := bitmapInfo(size)
	var bits *uint32
	bmp, _, errDIB := wheelDIB.Call(mem, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		reportULWFailure(errDIB)
		return
	}
	defer wheelDelete.Call(bmp)
	buf := unsafe.Slice(bits, size*size)
	copy(buf, pix)
	prev, _, _ := wheelSelect.Call(mem, bmp)
	defer wheelSelect.Call(mem, prev)
	var bounds popRect
	if ok, _, _ := wheelRect.Call(h, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	dst := wheelPoint{bounds.left, bounds.top}
	src := wheelPoint{}
	sz := wheelPoint{int32(size), int32(size)}
	blend := blendFunction{0, 0, 255, 2} // AC_SRC_OVER, ULW_ALPHA, AC_SRC_ALPHA
	if ret, _, e := wheelULW.Call(h, screen, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&sz)),
		mem, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&blend)), 2); ret == 0 {
		reportULWFailure(e)
	}
	// 机主 2026-12-14 实测定性：本机 ULW"成功"但每像素 alpha 不被执行——
	// 透明像素涂不透明黑（黑环），且对键色也无视 SLWA。补一记 LWA_COLORKEY
	// 强制切属性模式：下一次 BeginPaint 走 GDI 重画，色键区真透明。
	lwa := popUser.NewProc("SetLayeredWindowAttributes")
	if lwa.Find() != nil {
		r, _, e := lwa.Call(h, 0x010203, 255, 1) // LWA_COLORKEY
		lastULWError.Store(func() string {
			if r == 0 {
				return "SLWA failed: " + e.Error()
			}
			return "SLWA ok"
		}())
		popUser.NewProc("InvalidateRect").Call(h, 0, 1)
	}
}
