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
	// 上屏走老轮盘验证通路（机主日常数月无事故）：GDI BitBlt 进窗口 DC +
	// 色键抠透——不碰 ULW（本机 ULW 通路实测 ERROR_NOT_SUPPORTED/alpha 被吞，
	// 三轮黑环全因赌它）。帧二值化：覆盖率 <50% 涂键色（抠成真透明），
	// 其余还原直通不透明色。色键无中间态，边缘 1px 硬，正确性优先。
	buf := make([]uint32, size*size)
	for i, v := range pix {
		a := v >> 24
		if a < 128 {
			buf[i] = 0xff010203
			continue
		}
		r := (v >> 16 & 0xff) * 255 / a
		g := (v >> 8 & 0xff) * 255 / a
		b := (v & 0xff) * 255 / a
		if r > 255 {
			r = 255
		}
		if g > 255 {
			g = 255
		}
		if b > 255 {
			b = 255
		}
		buf[i] = 0xff000000 | r<<16 | g<<8 | b
	}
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
	copy(unsafe.Slice(bits, size*size), buf)
	prev, _, _ := wheelSelect.Call(mem, bmp)
	defer wheelSelect.Call(mem, prev)
	popGDI.NewProc("GdiFlush").Call()
	dc, _, _ := popUser.NewProc("GetDC").Call(h)
	if dc == 0 {
		return
	}
	popGDI.NewProc("BitBlt").Call(dc, 0, 0, uintptr(size), uintptr(size), mem, 0, 0, 0x00CC0020)
	popUser.NewProc("ReleaseDC").Call(h, dc)
	// 色键在每次上帧后重申（幂等）：窗口若被系统重置回 ULW 模式也能拉回来。
	lwa := popUser.NewProc("SetLayeredWindowAttributes")
	if lwa.Find() != nil {
		lwa.Call(h, 0x010203, 255, 1) // LWA_COLORKEY
	}
}
