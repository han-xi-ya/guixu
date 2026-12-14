//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"github.com/vivaui/viva/gfx"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/platform/windows/traymenu"
	gx "guixu/internal/ui"
)

type (
	uiTheme  = vivaui.Theme
	gfxColor = gfx.Color
)

// 托盘右键菜单：走自绘 traymenu 弹窗（本机 user32 菜单族 API 被第三方 UI
// 改造挂钩——MENUITEMINFOW 布局移位、位图槽失效，原生菜单不可信；traymenu
// 用与快捷轮盘同一条已验证的普通窗口+GDI 通路）。
// 图标直接取程序现成美术：功能条目 = internal/ui/logos 的 PNG 像素，
// EXE 条目 = 从文件抽系统图标，零重画。

var (
	shShell32  = syscall.NewLazyDLL("shell32.dll")
	shUser32   = syscall.NewLazyDLL("user32.dll")
	shGdi32    = syscall.NewLazyDLL("gdi32.dll")
	pExtractIC = shShell32.NewProc("ExtractIconExW")
	pDrawIconE = shUser32.NewProc("DrawIconEx")
	pDestroyIc = shUser32.NewProc("DestroyIcon")
	pCompDC2   = shGdi32.NewProc("CreateCompatibleDC")
	pDIBSec2   = shGdi32.NewProc("CreateDIBSection")
	pSelObj2   = shGdi32.NewProc("SelectObject")
	pDelDC2    = shGdi32.NewProc("DeleteDC")
	pDelObj2   = shGdi32.NewProc("DeleteObject")
	pGdiFl2    = shGdi32.NewProc("GdiFlush")
)

// exeIconRGBA 从 EXE 抽大图标并读成 RGBA 像素（traymenu 自行缩放）。
func exeIconRGBA(path string) (pix []byte, w, h, stride int) {
	var big, small uintptr
	if n, _, _ := pExtractIC.Call(uintptr(unsafe.Pointer(utf16PtrTP(path))), 0, uintptr(unsafe.Pointer(&big)), uintptr(unsafe.Pointer(&small)), 1); n == 0 {
		return nil, 0, 0, 0
	}
	hicon := big
	if hicon == 0 {
		hicon = small
	}
	if hicon == 0 {
		return nil, 0, 0, 0
	}
	defer pDestroyIc.Call(hicon)
	const size = 64
	var bi struct {
		size          uint32
		w, h          int32
		planes, bitsx uint16
		comp          uint32
		_             [20]byte
	}
	bi.size, bi.w, bi.h, bi.planes, bi.bitsx = 40, size, -size, 1, 32
	mem, _, _ := pCompDC2.Call(0)
	var bits *byte
	hb, _, _ := pDIBSec2.Call(mem, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hb == 0 || bits == nil {
		pDelDC2.Call(mem)
		return nil, 0, 0, 0
	}
	prev, _, _ := pSelObj2.Call(mem, hb)
	pDrawIconE.Call(mem, 0, 0, hicon, size, size, 0, 0, 3)
	pGdiFl2.Call()
	src := unsafe.Slice(bits, size*size*4)
	out := make([]byte, size*size*4)
	for i := range out {
		out[i] = src[i]
	}
	// DIB 是 BGRA → 转 RGBA
	for i := 0; i < len(out); i += 4 {
		out[i], out[i+2] = out[i+2], out[i]
	}
	pSelObj2.Call(mem, prev)
	pDelDC2.Call(mem)
	pDelObj2.Call(hb)
	return out, size, size, size * 4
}

func utf16PtrTP(s string) *uint16 {
	e := utf16.Encode([]rune(s))
	return &append(e, 0)[0]
}

// ref 把主题色（float RGBA 0..1）换算成 GDI COLORREF（BGR）。
func ref(r, g, b float32) uint32 {
	clamp := func(v float32) uint32 { return uint32(min(max(v, 0), 1)*255 + 0.5) }
	return clamp(b)<<16 | clamp(g)<<8 | clamp(r)
}

// showGuixuTrayMenu 组装并弹出托盘菜单（非阻塞：traymenu 自带线程）。
func showGuixuTrayMenu(p *gx.SettingsPanel, post func(func()), restore, quit func(), launch func(gx.TrayEntry) error, note func(string), theme gxTokens) {
	entries, err := gx.LoadTrayEntries(p.Root())
	if err != nil {
		post(func() { p.TrayNote = "托盘菜单配置读不了：" + err.Error() })
		return
	}
	style := traymenu.Style{
		BG:     ref(theme.PopoverR, theme.PopoverG, theme.PopoverB),
		Ink:    ref(theme.FgR, theme.FgG, theme.FgB),
		Hover:  ref(theme.HoverR, theme.HoverG, theme.HoverB),
		Sep:    ref(theme.BorderR, theme.BorderG, theme.BorderB),
		Border: ref(theme.BorderR, theme.BorderG, theme.BorderB),
		Accent: ref(theme.PrimaryR, theme.PrimaryG, theme.PrimaryB),
		Danger: ref(theme.DangerR, theme.DangerG, theme.DangerB),
		Muted:  ref(theme.MutedR, theme.MutedG, theme.MutedB),
	}
	items := []traymenu.Item{
		{Label: "恢复窗口", Run: restore},
		{Sep: true},
		{Head: true, Label: "归墟应用"},
	}
	for _, e := range entries {
		e := e
		it := traymenu.Item{Label: e.Label}
		if e.Feature != "" {
			if bmp, ok := gx.LogoPixels(e.Feature); ok {
				it.Icon, it.IconW, it.IconH, it.IconStride = bmp.Pix, bmp.Width, bmp.Height, bmp.Stride
			}
		} else if e.Path != "" {
			it.Icon, it.IconW, it.IconH, it.IconStride = exeIconRGBA(e.Path)
		}
		it.Run = func() {
			if err := launch(e); err != nil {
				note(fmt.Sprintf("%s：启动失败——%s", e.Label, err.Error()))
			}
		}
		items = append(items, it)
	}
	items = append(items, traymenu.Item{Sep: true}, traymenu.Item{Label: "退出归墟", Run: quit})
	traymenu.Show(items, style)
}

// gxTokens 是装配层从当前主题抽出的 7 组颜色（避免 traymenu 依赖 ui 层）。
type gxTokens struct {
	PopoverR, PopoverG, PopoverB float32
	FgR, FgG, FgB                float32
	HoverR, HoverG, HoverB       float32
	BorderR, BorderG, BorderB    float32
	PrimaryR, PrimaryG, PrimaryB float32
	DangerR, DangerG, DangerB    float32
	MutedR, MutedG, MutedB       float32
}

// tokensFrom 从主题抽菜单要用的色。
func tokensFrom(t uiTheme) gxTokens {
	c := func(col gfxColor) (float32, float32, float32) { return col.Red, col.Green, col.Blue }
	var k gxTokens
	k.PopoverR, k.PopoverG, k.PopoverB = c(t.Popover)
	k.FgR, k.FgG, k.FgB = c(t.PopoverForeground)
	k.HoverR, k.HoverG, k.HoverB = c(t.Hover)
	k.BorderR, k.BorderG, k.BorderB = c(t.Border)
	k.PrimaryR, k.PrimaryG, k.PrimaryB = c(t.Primary)
	k.DangerR, k.DangerG, k.DangerB = c(t.Danger)
	k.MutedR, k.MutedG, k.MutedB = c(t.MutedForeground)
	return k
}
