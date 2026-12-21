package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/traymenu"
	"guixu/internal/platform/windows/workset"
	"guixu/internal/ui"
)

func runPreferenceWindow(panel *ui.SettingsPanel, shell *ui.Shell, config app.Config, page vivaui.PageConfig, bg *windowBackground) error {
	defer traymenu.Close() // 原生循环异常返回、开窗失败也必须等待菜单收工。
	p := struct {
		*ui.SettingsPanel
		*ui.GeneralPreferenceState
	}{panel, new(ui.GeneralPreferenceState)}
	unbind := panel.BindGeneralWindow(p.GeneralPreferenceState)
	defer unbind()
	root, err := os.OpenRoot(p.Root())
	if os.IsNotExist(err) {
		err = os.MkdirAll(p.Root(), 0700)
		if err == nil {
			root, err = os.OpenRoot(p.Root())
		}
	}
	if err == nil {
		defer root.Close()
		err = root.MkdirAll("logs", 0700)
	}
	var logs *os.Root
	if err == nil {
		logs, err = root.OpenRoot("logs")
	}
	if err != nil {
		p.LogError = "无法打开日志目录：" + err.Error()
	}
	if logs != nil {
		defer logs.Close()
		p.OnRetentionChanged = func() {
			if err := pruneWindowLogs(logs, time.Now(), p.Prefs.RetentionDays()); err != nil {
				p.LogError = "日志清理失败：" + err.Error()
			} else {
				p.LogError = ""
			}
		}
		p.OnRetentionChanged()
	}
	record := func(event windowEvent) {
		if logs == nil {
			return
		}
		if err := writeWindowEvent(logs, time.Now(), event); err != nil {
			p.LogError = "日志写入失败：" + err.Error()
			fmt.Fprintln(os.Stderr, p.LogError)
		}
	}
	var cancel func()
	defer func() {
		if cancel != nil {
			cancel()
		}
	}()
	if logs != nil && os.Getenv("GUIXU_MEMLOG") != "" {
		// 内存取证模式：每 3 分钟一行堆现场，趋势自己会说话。
		ctx, stop := context.WithCancel(context.Background())
		cancel = stop
		go func() {
			t := time.NewTicker(3 * time.Minute)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case now := <-t.C:
					_ = writeWindowMem(logs, now)
				}
			}
		}()
	}
	// Viva 会把窗口回调 panic 转成 firstErr；把堆栈送到已连接的终端，
	// 使 code=1 的真实来源可定位。窗口日志仍只落封闭词表事件。
	app.SetFaultHandler(func(f app.Fault) {
		fmt.Fprintf(os.Stderr, "guixu: viva %s: %s\n%s\n", f.Where, f.Message, f.Stack)
	})
	defer app.SetFaultHandler(nil)
	err = app.RunApplication(func(a *app.Application) error {
		stopping := false
		requestQuit := func() {
			if stopping {
				return
			}
			stopping = true
			record(windowQuitRequested)
			// 原生菜单可能正向主窗口交接焦点；等待期间主循环继续泵消息。
			go func() {
				traymenu.Close()
				a.Post(func() { record(windowTrayMenuStopped); a.Quit() })
			}()
		}
		var w *app.Window
		config.OnCloseRequest = func(_ func()) {
			if p.TrayAvailable && p.Prefs.CloseToTray {
				w.Hide()
				if bg != nil {
					bg.setActive(false)
				}
				record(windowHidden)
				go workset.Trim() // 收进托盘即交还工作集：驻留数字不该挂着图形高点
			} else {
				requestQuit()
			}
		}
		config.OnMinimize = func(minimized bool) {
			if minimized {
				go workset.Trim() // 最小化即交还工作集：看不见就不占着
			} else {
				kickPresence() // 从最小化回来：补一轮在场
			}
		}
		config.OnActivate = func() { // 切回归墟窗口 = 刷新在场，零轮询
			if bg != nil {
				bg.setActive(true)
			}
			kickPresence()
		}
		config.OnDeactivate = func() gfx.EventResult {
			if bg != nil {
				bg.setActive(false)
			}
			return gfx.EventResult{}
		}
		onClosed := config.OnClosed
		config.OnClosed = func() {
			stopping = true
			if onClosed != nil {
				onClosed()
			}
			record(windowClosed)
		}
		if !app.HighContrast() {
			configureCaption(&config, &page)
		}
		var err error
		w, err = vivaui.OpenWindow(a, config, page)
		if err != nil {
			return err
		}
		if bg != nil {
			bg.attach(w)
		}
		restore := func() {
			hidden := w.Hidden()
			w.Show()
			if bg != nil {
				bg.setActive(true)
			}
			if hidden {
				record(windowRestored)
			}
			kickPresence()
		}
		// Application.Post 直接进入原生消息环；Invalidator.Post 的返回值是 bool，
		// 不能用 interface{ Post(func()) } 断言，否则会落回菜单线程直接执行。
		post := func(fn func()) {
			a.Post(func() {
				if !stopping {
					fn()
					page.Invalidator.Invalidate()
				}
			})
		}
		if err := ui.SeedTrayDefaults(p.Root()); err != nil {
			p.LogError = "托盘默认条目播种失败：" + err.Error()
		}
		// 轮盘/托盘点自研功能：恢复窗口 → 切到该页（Post 自带重绘）。
		setWheelNavigator(func(id string) {
			post(func() {
				restore()
				shell.Select(id, ui.PageHosted)
			})
		})
		setWheelWindowRestorer(func() {
			post(restore)
		})
		toggle := func() {
			if w.Hidden() {
				restore()
				return
			}
			w.Hide()
			if bg != nil {
				bg.setActive(false)
			}
			go workset.Trim()
		}
		// Quit 本身允许任意 goroutine；统一投回主循环，串行记录和关停。
		tray := newTrayMenuHost(panel, post, func() {
			post(requestQuit)
		}, func() uiTheme { return shell.Palette() })
		_, err = a.AddStatusItem(app.StatusItemConfig{
			Tooltip: "归墟", Icon: app.StatusIcon{Size: config.Icon.Size, RGBA: config.Icon.RGBA},
			// 不配 Menu：右键也交回 OnClick，走自绘菜单（带现成 logo 位图）。
			OnClick: func(s app.StatusClick) {
				if stopping {
					return
				}
				if s.Button == gfx.PointerButtonSecondary {
					tray.popup()
					return
				}
				toggle()
			},
		})
		p.TrayAvailable = err == nil
		if err != nil {
			p.TrayError = err.Error()
		}
		page.Invalidator.Invalidate()
		record(windowOpened)
		if logs != nil {
			var schedule func()
			schedule = func() {
				now := time.Now()
				y, m, d := now.Date()
				next := time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
				cancel = a.PostAfter(next.Sub(now), func() { p.OnRetentionChanged(); page.Invalidator.Invalidate(); schedule() })
			}
			schedule()
		}
		return nil
	})
	traymenu.Close()
	if err != nil {
		record(windowLoopFailed)
		return fmt.Errorf("窗口消息循环结束：%w", err)
	}
	record(windowLoopReturned)
	return nil
}

func configureCaption(config *app.Config, page *vivaui.PageConfig) {
	const height = 32
	config.WindowMode, config.TitlebarHeight = app.WindowCustomTitlebar, height
	config.WindowBorderColor = func() app.Color {
		bg := page.Theme.Background
		return app.Color{Red: float64(bg.Red), Green: float64(bg.Green), Blue: float64(bg.Blue), Alpha: 1}
	}
	config.WindowControls = func() app.WindowControlsStyle {
		t := page.Theme
		return app.WindowControlsStyle{Foreground: t.Foreground, Hover: t.Hover, Pressed: t.Accent,
			Minimize: "最小化", Maximize: "最大化", Restore: "还原", CloseName: "关闭"}
	}
	icon := captionIcon(config.Icon)
	body := page.View
	page.View = func(c vivaui.C) {
		vivaui.Column(c).Fill().Background(c.Theme().Background).Children(func() {
			ui.WindowCaption(c, height, icon)
			vivaui.Column(c).FillWidth().Basis(0).Grow(1).Children(func() { body(c) })
		})
	}
}

// Keep only a small premultiplied BGRA image for the caption, not another full-size icon.
func captionIcon(icon app.WindowIcon) gfx.Bitmap {
	if icon.Size == 0 {
		return gfx.Bitmap{}
	}
	const size = 32
	pix := make([]byte, size*size*4)
	for y := range size {
		for x := range size {
			i := 4 * ((y*icon.Size/size)*icon.Size + x*icon.Size/size)
			dst := pix[4*(y*size+x):]
			a := uint16(icon.RGBA[i+3])
			for j := range 3 {
				dst[j] = uint8((uint16(icon.RGBA[i+2-j])*a + 127) / 255)
			}
			dst[3] = byte(a)
		}
	}
	return gfx.Bitmap{ID: 0x47584341, Width: size, Height: size, Stride: 4 * size, Pix: pix}
}
