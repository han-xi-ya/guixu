//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
	"unicode/utf16"
	"unsafe"

	gx "guixu/internal/ui"
)

// 归墟自绘托盘菜单。viva 的原生状态项菜单是纯文本 AppendMenuW，装不下程序
// 自己的 logo 美术；这里直接走 Win32——InsertMenuItemW + MIIM_BITMAP 挂
// 32bpp DIB（Vista 起系统按 alpha 合成），条目图标与界面里的功能页图标
// 同源同形。右键由 StatusItem.OnClick 截获（不配 Menu 时系统把右键也交回
// 应用），TrackPopupMenuEx 的模态循环挂在事件循环线程上——与 viva 自己
// 弹菜单同一条路。

var (
	tpUser32         = syscall.NewLazyDLL("user32.dll")
	tpShell32        = syscall.NewLazyDLL("shell32.dll")
	tpGdi32          = syscall.NewLazyDLL("gdi32.dll")
	tpUxtheme        = syscall.NewLazyDLL("uxtheme.dll")
	tpKernel32       = syscall.NewLazyDLL("kernel32.dll")
	pCreatePopupMenu = tpUser32.NewProc("CreatePopupMenu")
	pDestroyMenu     = tpUser32.NewProc("DestroyMenu")
	pInsertMenuItem  = tpUser32.NewProc("InsertMenuItemW")
	pTrackPopupMenu  = tpUser32.NewProc("TrackPopupMenuEx")
	pGetCursorPos    = tpUser32.NewProc("GetCursorPos")
	pSetForeground   = tpUser32.NewProc("SetForegroundWindow")
	pGetSysMetrics   = tpUser32.NewProc("GetSystemMetrics")
	pDestroyIcon     = tpUser32.NewProc("DestroyIcon")
	pDrawIconEx      = tpUser32.NewProc("DrawIconEx")
	pExtractIconEx   = tpShell32.NewProc("ExtractIconExW")
	pCreateDIB       = tpGdi32.NewProc("CreateDIBSection")
	pCompatDC        = tpGdi32.NewProc("CreateCompatibleDC")
	pDeleteDC        = tpGdi32.NewProc("DeleteDC")
	pDeleteObj       = tpGdi32.NewProc("DeleteObject")
	pSelectObj       = tpGdi32.NewProc("SelectObject")
	pStretchMode     = tpGdi32.NewProc("SetStretchBltMode")
	pGdiFlush        = tpGdi32.NewProc("GdiFlush")
	pGetProcAddr     = tpKernel32.NewProc("GetProcAddress")
)

const (
	miimID      = 0x0002
	miimBitmap  = 0x0080
	miimString  = 0x0040
	miimFType   = 0x0100
	mftSeparat  = 0x0800
	tpmRightBtn = 0x0002
	tpmRetCmd   = 0x0100
	tpmBottom   = 0x0020
	smSMICON    = 49 // 小图标边长（随系统缩放）
)

const (
	trayIDRestore = 0x4701
	trayIDQuit    = 0x47FF
)

type menuItemInfo struct {
	cbSize, fMask, fType, fState, wID uint32
	hbmpChecked, hbmpUnchecked        uintptr
	hbmpItem, dwTypeData              uintptr
	cch                               uint32
	_                                 uint32
	dwItemData                        uintptr
}

type dibInfoHeader struct {
	size          uint32
	width, height int32
	planes, bits  uint16
	compression   uint32
	imageSize     uint32
	xPels, yPels  int32
	clused, imp   uint32
}

// popupItem 是一条菜单项的模型（纯数据，可离线测）。
type popupItem struct {
	id    int
	title string
	sep   bool
	entry *gx.TrayEntry // 非 nil = 托盘条目（带图标来源）
}

// trayPopupItems 把托盘清单编成菜单模型：恢复窗口 / 条目 / 退出。
func trayPopupItems(entries []gx.TrayEntry) []popupItem {
	items := []popupItem{{id: trayIDRestore, title: "恢复窗口"}, {sep: true}}
	for i := range entries {
		e := &entries[i]
		items = append(items, popupItem{id: i + 2, title: e.Label, entry: e})
	}
	return append(items, popupItem{sep: true}, popupItem{id: trayIDQuit, title: "退出归墟"})
}

// allowDarkMenusTP 与 viva 同款：让系统在深色主题下画深色菜单。
var darkOnce bool

func allowDarkMenusTP() {
	if darkOnce {
		return
	}
	darkOnce = true
	if tpUxtheme.Load() != nil {
		return
	}
	mode, _, _ := pGetProcAddr.Call(tpUxtheme.Handle(), 135) // SetPreferredAppMode
	flush, _, _ := pGetProcAddr.Call(tpUxtheme.Handle(), 136)
	if mode == 0 || flush == 0 {
		return
	}
	syscall.SyscallN(mode, 1) // PreferredAppMode::AllowDark
	syscall.SyscallN(flush)
}

func utf16PtrTP(s string) *uint16 { return &utf16.Encode([]rune(s))[0] }

// newARGBDIB 建一张 size×size 的 32bpp 顶向 DIB，返回位图与像素首地址。
func newARGBDIB(size int) (uintptr, *byte) {
	var h dibInfoHeader
	h.size = 40
	h.width = int32(size)
	h.height = -int32(size)
	h.planes = 1
	h.bits = 32
	mem, _, _ := pCompatDC.Call(0)
	var bits *byte
	bmp, _, _ := pCreateDIB.Call(mem, uintptr(unsafe.Pointer(&h)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	pDeleteDC.Call(mem)
	if bmp == 0 || bits == nil {
		if bmp != 0 {
			pDeleteObj.Call(bmp)
		}
		return 0, nil
	}
	return bmp, bits
}

// logoMenuBitmap 把 internal/ui/logos 的美术缩成菜单小图标：
// alpha 加权盒降采样，输出直通 BGRA+alpha 的 DIB。
func logoMenuBitmap(id string, size int) uintptr {
	src, ok := gx.LogoPixels(id)
	if !ok || src.Width < 2 || size < 2 {
		return 0
	}
	hb, dst := newARGBDIB(size)
	if hb == 0 {
		return 0
	}
	side, stride := src.Width, src.Stride
	out := unsafe.Slice((*uint32)(unsafe.Pointer(dst)), size*size)
	for y := range size {
		for x := range size {
			x0, y0 := x*side/size, y*side/size
			x1, y1 := max((x+1)*side/size, x0+1), max((y+1)*side/size, y0+1)
			var r, g, b, a uint32
			var n int
			for sy := y0; sy < y1 && sy < side; sy++ {
				row := src.Pix[sy*stride:]
				for sx := x0; sx < x1 && sx < side; sx++ {
					p := row[sx*4:]
					al := uint32(p[3])
					r += uint32(p[0]) * al
					g += uint32(p[1]) * al
					b += uint32(p[2]) * al
					a += al
					n++
				}
			}
			if a == 0 || n == 0 {
				out[y*size+x] = 0
				continue
			}
			// Σc·α / Σα = 有效色均值；α 均值独立存放（直通 alpha）。
			out[y*size+x] = (a/uint32(n))<<24 | (b/a)<<16 | (g/a)<<8 | (r / a)
		}
	}
	pGdiFlush.Call()
	return hb
}

// exeMenuBitmap 取本机 EXE 的大图标缩成菜单小图（与资源管理器观感一致）。
func exeMenuBitmap(path string, size int) uintptr {
	var hicon uintptr
	if n, _, _ := pExtractIconEx.Call(uintptr(unsafe.Pointer(utf16PtrTP(path))), 0, uintptr(unsafe.Pointer(&hicon)), 0, 1); n == 0 || hicon == 0 {
		return 0
	}
	defer pDestroyIcon.Call(hicon)
	hb, _ := newARGBDIB(size)
	if hb == 0 {
		return 0
	}
	mem, _, _ := pCompatDC.Call(0)
	prev, _, _ := pSelectObj.Call(mem, hb)
	pStretchMode.Call(mem, 4) // HALFTONE
	pDrawIconEx.Call(mem, 0, 0, hicon, uintptr(size), uintptr(size), 0, 0, 3)
	pGdiFlush.Call()
	pSelectObj.Call(mem, prev)
	pDeleteDC.Call(mem)
	return hb
}

// trackTrayPopup 弹菜单并返回选中项 id（0 = 没选）。owner 是消息归属窗口。
func trackTrayPopup(owner uintptr, items []popupItem, bitmaps []uintptr) int {
	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return 0
	}
	defer pDestroyMenu.Call(menu)
	for i, it := range items {
		var mi menuItemInfo
		mi.cbSize = uint32(unsafe.Sizeof(mi))
		if it.sep {
			mi.fMask = miimFType
			mi.fType = mftSeparat
		} else {
			mi.fMask = miimFType | miimString | miimID
			title := utf16PtrTP(it.title)
			mi.dwTypeData = uintptr(unsafe.Pointer(title))
			mi.wID = uint32(it.id)
			if i < len(bitmaps) && bitmaps[i] != 0 {
				mi.fMask |= miimBitmap
				mi.hbmpItem = bitmaps[i]
			}
		}
		pInsertMenuItem.Call(menu, uintptr(i), 1, uintptr(unsafe.Pointer(&mi)))
	}
	var pt struct{ x, y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	allowDarkMenusTP()
	pSetForeground.Call(owner)
	chosen, _, _ := pTrackPopupMenu.Call(menu, tpmRightBtn|tpmRetCmd|tpmBottom, uintptr(pt.x), uintptr(pt.y), owner, 0)
	return int(chosen)
}

// showGuixuTrayMenu 在右键回调里弹归墟托盘菜单（事件循环线程，模态跟踪安全）。
func showGuixuTrayMenu(p *gx.SettingsPanel, post func(func()), restore, quit func(), launch func(gx.TrayEntry) error, note func(string)) {
	entries, err := gx.LoadTrayEntries(p.Root())
	if err != nil {
		post(func() { p.TrayNote = "托盘菜单配置读不了：" + err.Error() })
		return
	}
	items := trayPopupItems(entries)
	size, _, _ := pGetSysMetrics.Call(smSMICON)
	if size < 16 {
		size = 16
	}
	bitmaps := make([]uintptr, len(items))
	for i, it := range items {
		if it.entry == nil {
			continue
		}
		if it.entry.Feature != "" {
			bitmaps[i] = logoMenuBitmap(it.entry.Feature, int(size))
		} else if it.entry.Path != "" {
			bitmaps[i] = exeMenuBitmap(it.entry.Path, int(size))
		}
	}
	defer func() {
		for _, hb := range bitmaps {
			if hb != 0 {
				pDeleteObj.Call(hb)
			}
		}
	}()
	chosen := trackTrayPopup(trayOwnerWindow(), items, bitmaps)
	switch {
	case chosen == trayIDRestore:
		restore()
	case chosen == trayIDQuit:
		quit()
	case chosen >= 2 && chosen-2 < len(entries):
		e := entries[chosen-2]
		go func() {
			if err := launch(e); err != nil {
				note(fmt.Sprintf("%s：启动失败——%s", e.Label, err.Error()))
			}
		}()
	}
}

// trayOwnerWindow 找本进程窗口做菜单宿主（TrackPopupMenuEx 只要求一个能
// 收 WM_COMMAND 的句柄；优先可见窗口）。
func trayOwnerWindow() uintptr {
	pid := uint32(os.Getpid())
	user32 := tpUser32
	var visible, any uintptr
	cb := syscall.NewCallback(func(hwnd, lparam uintptr) uintptr {
		var wpid uint32
		user32.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if wpid != pid || any != 0 && (visible != 0 || hwnd == any) {
			return 1
		}
		any = hwnd
		if vis, _, _ := user32.NewProc("IsWindowVisible").Call(hwnd); vis != 0 {
			visible = hwnd
		}
		return 1
	})
	user32.NewProc("EnumWindows").Call(cb, 0)
	if visible != 0 {
		return visible
	}
	return any
}
