package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"guixu/internal/ledger"
)

func TestLocalVersionInteractionFrames(t *testing.T) {
	const id, current, other = "airsnip", "1.1.2", "1.0.0"
	const directory = `D:\Apps\AirSnip\1.1.2`
	root := isolateRoot(t)
	for _, width := range []int{640, 1080} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			seed(t, root, id, current, ledger.KindFetch, true)
			const height = 720
			s, m := NewShell(), NewModel()
			m.Select(id)
			s.Select(id, PageHosted)
			selected := current
			var complete func(error, string)
			p := HostedVersionPanel{
				Load: func(string) ([]LocalVersionRow, error) {
					return []LocalVersionRow{
						{Version: current, Directory: directory, Selected: selected == current},
						{Version: other, Directory: `D:\Apps\AirSnip\1.0.0`, Selected: selected == other},
					}, nil
				},
				Select: func(target, version string, done func(error, string)) {
					if target != id || version != other {
						t.Fatalf("切换目标为 %s@%s", target, version)
					}
					complete = done
				},
			}
			m.SetVersionsPanel(func(c ui.C, target string) { p.View(c, target, m) })
			m.SetRemoteLoader(func(_ string, deliver func(RemoteVersions)) { deliver(RemoteVersions{}) })
			palette := s.Palette()
			page := ui.NewPage(ui.PageConfig{Theme: &palette, View: func(c ui.C) { s.Page(c, m.Hosted) }})
			session, err := headless.Open(ui.Configure(page, app.Config{Width: width, Height: height}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			d := session.Driver()
			window := gfx.Rect{Width: float32(width), Height: height}
			frame := visualFrame(t, d)
			visible := func(value string) gfx.Rect {
				t.Helper()
				for _, l := range frame.Labels {
					if strings.HasPrefix(l.Value, value) && within(window, l.Bounds) && (!l.Clipped || within(l.Clip, l.Bounds)) {
						return l.Bounds
					}
				}
				t.Fatalf("未找到完整可见的文字 %q", value)
				return gfx.Rect{}
			}
			click := func(value string) {
				t.Helper()
				b := visualHit(t, frame, gfx.RoleButton, value).Bounds
				if !within(window, b) {
					t.Fatalf("按钮 %q 超出窗口：%v", value, b)
				}
				if err := d.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
					t.Fatal(err)
				}
				frame = visualFrame(t, d)
			}
			capture := func(state string) {
				t.Helper()
				if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
					if err := session.Screenshot(filepath.Join(dir, fmt.Sprintf("gx-local-%d-%s.png", width, state))); err != nil {
						t.Fatal(err)
					}
				}
			}
			click("版本管理")
			first := func(a, b string) bool {
				x, y := visible(a), visible(b)
				return x.Y+x.Height <= y.Y || (y.Y+y.Height > x.Y && x.X < y.X)
			}
			visible("当前")
			for _, l := range frame.Labels {
				if strings.HasPrefix(l.Value, "注：") {
					t.Fatalf("卡片下方还画着流水说明：%q", l.Value)
				}
			}
			if !first(current, other) {
				t.Fatal("当前版未排在其他版本前")
			}
			capture("current")
			click("详情")
			visible("安装路径：" + directory)
			visible("安装凭据：")
			capture("details")
			click("收起")
			for _, l := range frame.Labels {
				if strings.Contains(l.Value, directory) {
					t.Fatal("收起后仍展示安装路径")
				}
			}
			request := func() {
				t.Helper()
				complete = nil
				click("设为当前")
				if complete == nil {
					t.Fatal("点击未提交切换请求")
				}
			}
			request()
			complete(errors.New("缺少程序"), "")
			frame = visualFrame(t, d)
			visible("切换失败：缺少程序")
			visible("当前")
			capture("error")
			request()
			selected = other
			m.own.RecordTakeover(id, other, ledger.TakeoverRecord{Kind: ledger.KindFetch})
			if err := m.own.SetActive(id, other, "测试切换"); err != nil {
				t.Fatal(err)
			}
			if err := m.own.Write(root); err != nil {
				t.Fatal(err)
			}
			complete(nil, "")
			frame = visualFrame(t, d)
			if !first(current, other) {
				t.Fatal("切换下次启动版本改变了卡片顺序")
			}
			visible("下次启动使用 " + other)
			capture("switched")
		})
	}
}
