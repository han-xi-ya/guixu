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

// paintCount 累计成功上屏帧数（诊断面）。
var paintCount atomic.Int64

// probeKeep 探针保活开关（仅测试置位）。
var probeKeep atomic.Bool

// lastKillMsg 记录销毁窗口的消息（诊断面）。
var lastKillMsg atomic.Int64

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
func paintWheelDC(dc uintptr, p *popup) {
	size := p.size
	pix := renderWheel(p, size)
	screen, _, _ := popUser.NewProc("GetDC").Call(0)
	mem, _, _ := popGDI.NewProc("CreateCompatibleDC").Call(screen)
	var bmi wheelBitmapInfo
	bmi = bitmapInfo(size)
	var bits uintptr
	bmp, _, _ := popGDI.NewProc("CreateDIBSection").Call(mem, uintptr(unsafe.Pointer(&bmi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		lastULWError.Store("probe DIB fail")
		popUser.NewProc("ReleaseDC").Call(0, screen)
		return
	}
	prev, _, _ := wheelSelect.Call(mem, bmp)
	copy(unsafe.Slice((*uint32)(unsafe.Pointer(bits)), size*size), pix)
	popGDI.NewProc("GdiFlush").Call()
	popGDI.NewProc("BitBlt").Call(dc, 0, 0, uintptr(size), uintptr(size), mem, 0, 0, 0x00CC0020)
	popGDI.NewProc("GdiFlush").Call()
	wheelSelect.Call(mem, prev)
	popGDI.NewProc("DeleteObject").Call(bmp)
	popGDI.NewProc("DeleteDC").Call(mem)
	popUser.NewProc("ReleaseDC").Call(0, screen)
	paintCount.Add(1)
}
