//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/assets"
	"guixu/internal/systemtool"
	"guixu/internal/ui"
)

// Each fixture owns its native loop and status item in a child process. It opens
// runPreferenceWindow directly with a temporary data root; production instance
// ownership and existing user windows are never touched.
func TestNativePreferenceQuitProcess(t *testing.T) {
	mode := os.Getenv("GUIXU_PREFERENCE_EXIT_FIXTURE")
	if mode == "" {
		for _, mode := range []string{"tray-quit", "window-close-with-menu", "system-tool-icons"} {
			t.Run(mode, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativePreferenceQuitProcess$", "-test.count=1")
				cmd.Env = append(os.Environ(), "GUIXU_PREFERENCE_EXIT_FIXTURE="+mode)
				cmd.WaitDelay = time.Second
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("native exit %s: %v (context: %v)\n%s", mode, err, ctx.Err(), out)
				}
			})
		}
		return
	}

	root := t.TempDir()
	if mode == "system-tool-icons" {
		var entries []ui.TrayEntry
		for tool := range systemtool.Catalog() {
			entries = append(entries, ui.TrayEntry{Label: tool.Name, Feature: tool.ShortcutID()})
		}
		if err := ui.SaveTrayEntries(root, entries); err != nil {
			t.Fatal(err)
		}
	}
	panel := ui.NewSettings(root)
	panel.Prefs.CloseToTray = false
	shell := ui.NewShell()
	defer shell.CloseAppearance()
	palette := shell.Palette()
	inv := new(app.Invalidator)
	icon, err := assets.WindowIcon()
	if err != nil {
		t.Fatal(err)
	}
	title := fmt.Sprintf("guixu exit fixture %d", os.Getpid())
	user := syscall.NewLazyDLL("user32.dll")
	find := user.NewProc("FindWindowExW")
	pidOf := user.NewProc("GetWindowThreadProcessId")
	post := user.NewProc("PostMessageW")
	// FindWindowEx enumerates only windows of this class, but messages are sent
	// solely after verifying that the window belongs to this fixture process.
	owned := func(class, title string) uintptr {
		cn, _ := syscall.UTF16PtrFromString(class)
		var name *uint16
		if title != "" {
			name, _ = syscall.UTF16PtrFromString(title)
		}
		var after uintptr
		for {
			h, _, _ := find.Call(0, after, uintptr(unsafe.Pointer(cn)), uintptr(unsafe.Pointer(name)))
			if h == 0 {
				return 0
			}
			var pid uint32
			pidOf.Call(h, uintptr(unsafe.Pointer(&pid)))
			if pid == uint32(os.Getpid()) {
				return h
			}
			after = h
		}
	}
	result := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(6 * time.Second)
		waitWindow := func(class, title string) uintptr {
			for time.Now().Before(deadline) {
				if h := owned(class, title); h != 0 {
					return h
				}
				time.Sleep(10 * time.Millisecond)
			}
			return 0
		}
		main := waitWindow("VivaNativeWindow", title)
		fail := func(err error) {
			result <- err
			if main != 0 {
				post.Call(main, 0x0010, 0, 0)
			}
		}
		status := waitWindow("VivaStatusWindow", "")
		if main == 0 || status == 0 {
			fail(fmt.Errorf("native fixture did not open its window/status item"))
			return
		}
		// Viva 0.6.12: first application status item is id=2; notify v4 packs
		// WM_CONTEXTMENU and id into lParam. This exercises the real tray host.
		post.Call(status, 0x8010, 0, 2<<16|0x007b)
		menu := waitWindow("Guixu.TrayMenu", "")
		if menu == 0 {
			fail(fmt.Errorf("real tray menu did not open"))
			return
		}
		if mode == "system-tool-icons" {
			if err := verifyTrayIconPixels(user, menu); err != nil {
				fail(err)
				return
			}
		}
		if mode == "window-close-with-menu" {
			post.Call(main, 0x0010, 0, 0)
		} else {
			var rc struct{ l, t, r, b int32 }
			user.NewProc("GetClientRect").Call(menu, uintptr(unsafe.Pointer(&rc)))
			// Quit is the final row, with its center safely inside any DPI scale.
			y := max(rc.b-8, 1)
			post.Call(menu, 0x0202, 0, uintptr(uint32(y)<<16|20))
		}
		result <- nil
	}()
	err = runPreferenceWindow(panel, shell, app.Config{Title: title, Width: 320, Height: 240, Icon: icon}, vivaui.PageConfig{
		Theme: &palette, Invalidator: inv,
		View: func(c vivaui.C) { vivaui.Text(c, "退出回归") },
	}, nil)
	if err != nil {
		t.Fatalf("native loop returned error: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "logs", logPrefix+time.Now().Format(time.DateOnly)+".log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	previous := -1
	for _, event := range []string{"quit_requested", "tray_menu_stopped", "closed", "loop_returned"} {
		i := strings.Index(log, " "+event+"\n")
		if i <= previous {
			t.Fatalf("missing/out-of-order exit event %s:\n%s", event, log)
		}
		previous = i
	}
	for _, class := range []string{"Guixu.TrayMenu", "VivaStatusWindow"} {
		if h := owned(class, ""); h != 0 {
			t.Fatalf("native loop returned with %s window still alive", class)
		}
	}
}

// Sample the native menu's painted icon column. Text and the hover accent are outside it.
func verifyTrayIconPixels(user *syscall.LazyDLL, hwnd uintptr) error {
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	scale := float64(max(dpi, 96)) / 96
	rowHeight, iconSize := int(34*scale), int(18*scale)
	x0 := int(12*scale) + int(3*scale)
	user.NewProc("UpdateWindow").Call(hwnd)
	dc, _, _ := user.NewProc("GetDC").Call(hwnd)
	if dc == 0 {
		return fmt.Errorf("无法读取托盘菜单像素")
	}
	defer user.NewProc("ReleaseDC").Call(hwnd, dc)
	getPixel := syscall.NewLazyDLL("gdi32.dll").NewProc("GetPixel")
	row := 0
	for tool := range systemtool.Catalog() {
		y0 := int(scale) + row*rowHeight + (rowHeight-iconSize)/2
		colored := 0
		for y := y0; y < y0+iconSize; y++ {
			for x := x0; x < x0+iconSize; x++ {
				color, _, _ := getPixel.Call(dc, uintptr(x), uintptr(y))
				r, g, b := int(color&255), int(color>>8&255), int(color>>16&255)
				if max(r, g, b)-min(r, g, b) > 35 {
					colored++
				}
			}
		}
		if colored < iconSize {
			return fmt.Errorf("托盘菜单未画出 %s 的图标（彩色像素 %d）", tool.Name, colored)
		}
		row++
	}
	return nil
}
