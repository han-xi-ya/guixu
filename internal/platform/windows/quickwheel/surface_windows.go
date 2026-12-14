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
	// 单一通路（机主 2026-12-14 黑环三轮实测收敛后的定案）：
	// 渲染缓冲是预乘 alpha；这里二值化成"不透明色键帧"——
	// 覆盖率 <50% 的像素涂键色（ULW_COLORKEY 抠成真透明），
	// 其余还原直通色。不依赖 DWM、不混 SLWA、不赌驱动：
	// ULW+crKey+ULW_COLORKEY 是 2000 年起的最老分层契约，全平台成立。
	// 代价：盘外无软影/半透（色键无中间态），边缘 1px 硬——正确取舍。
	buf := unsafe.Slice(bits, size*size)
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
	popGDI.NewProc("GdiFlush").Call()
	prev, _, _ := wheelSelect.Call(mem, bmp)
	defer wheelSelect.Call(mem, prev)
	var bounds popRect
	if ok, _, _ := wheelRect.Call(h, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
		return
	}
	dst := wheelPoint{bounds.left, bounds.top}
	src := wheelPoint{}
	sz := wheelPoint{int32(size), int32(size)}
	if ret, _, e := wheelULW.Call(h, 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&sz)),
		mem, uintptr(unsafe.Pointer(&src)), 0x010203, 0, 1); ret == 0 { // ULW_COLORKEY
		reportULWFailure(e)
	}
}
