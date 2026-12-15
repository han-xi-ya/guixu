package ui

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func TestLocalVersionPanelUsesLocalSelection(t *testing.T) {
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	const id, version, dir = "example", "imported-0123456789ab", "X:\\example\\portable"
	m := &Model{}
	var done func(error, string)
	selected := false
	viewID := id
	panel := HostedVersionPanel{
		Load: func(string) ([]LocalVersionRow, error) {
			return []LocalVersionRow{{Version: version, Directory: dir, Selected: selected},
				{Version: "1.0", Problem: "缺少程序"}}, nil
		},
		Select: func(target, v string, cb func(error, string)) {
			if target != id || v != version {
				t.Fatalf("unexpected selection %s@%s", target, v)
			}
			done = cb
		},
		OpenDirectory: func(target, v string) error {
			if target != id || v != version {
				t.Fatalf("unexpected directory target %s@%s", target, v)
			}
			return errors.New("目录已移除")
		},
		OpenRepository: func(string) error { return errors.New("浏览器不可用") },
	}
	d := visualDriver(t, NewShell(), func(c ui.C) {
		ui.Column(c).Fill().Children(func() { panel.View(c, viewID, m) })
	})
	if err := d.Resize(920, 640); err != nil {
		t.Fatal(err)
	}
	click := func(label string) {
		t.Helper()
		h := visualHit(t, visualFrame(t, d), gfx.RoleButton, label)
		if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		visualFrame(t, d)
	}
	hidden := func(value string) {
		t.Helper()
		for _, l := range visualFrame(t, d).Labels {
			if l.Value == value {
				t.Fatalf("收起详情时仍显示 %q", value)
			}
		}
	}
	hidden("安装路径：" + dir)
	hidden("打开安装目录")
	click("详情")
	click("打开安装目录")
	frame := visualFrame(t, d)
	path := visualLabel(t, frame, "安装路径："+dir)
	heading := visualLabel(t, frame, version+" · 安装详情")
	if path.Bounds.Y <= heading.Bounds.Y {
		t.Fatal("安装路径没有显示在展开版本的详情标题下方")
	}
	visualLabel(t, frame, "打开目录失败：目录已移除")
	visualLabel(t, visualFrame(t, d), "落位无法验证：缺少程序")
	visualLabel(t, visualFrame(t, d), "未登记安装凭据")
	click("详情")
	visualLabel(t, visualFrame(t, d), "安装路径未确认")
	hidden("安装路径：" + dir)
	hidden("打开目录失败：目录已移除")
	click("打开官方仓库")
	visualLabel(t, visualFrame(t, d), "打开官方仓库失败：浏览器不可用")
	click("设为当前")
	if done == nil {
		t.Fatal("没有提交切换请求")
	}
	hidden("安装路径未确认")
	viewID = "another"
	hidden("正在验证 " + version)
	viewID = id
	click("打开官方仓库")
	done(errors.New("过期请求"), "")
	visualLabel(t, visualFrame(t, d), "打开官方仓库失败：浏览器不可用")
	hidden("切换失败：过期请求")
	done = nil
	click("设为当前")
	if done == nil {
		t.Fatal("旧请求完成后未能再次切换")
	}
	selected = true
	done(nil, "")
	visualLabel(t, visualFrame(t, d), "当前")
	visualLabel(t, visualFrame(t, d), "下次启动使用 "+version+"；未更改运行中的进程。")
}

func TestLocalVersionGridPreservesLoadOrder(t *testing.T) {
	panel := HostedVersionPanel{
		Load: func(string) ([]LocalVersionRow, error) {
			return []LocalVersionRow{{Version: "current"}, {Version: "older", Selected: true}, {Version: "legacy"}}, nil
		},
	}
	m := &Model{}
	d := visualDriver(t, NewShell(), func(c ui.C) {
		ui.Column(c).Fill().Children(func() { panel.View(c, "example", m) })
	})
	if err := d.Resize(760, 640); err != nil {
		t.Fatal(err)
	}
	frame := visualFrame(t, d)
	active := visualLabel(t, frame, "current")
	older := visualLabel(t, frame, "older")
	legacy := visualLabel(t, frame, "legacy")
	if active.Bounds.Y+active.Bounds.Height <= older.Bounds.Y || active.Bounds.X >= older.Bounds.X || legacy.Bounds.Y <= active.Bounds.Y+active.Bounds.Height {
		t.Fatalf("卡片顺序或换行有误：%+v %+v %+v", active.Bounds, older.Bounds, legacy.Bounds)
	}
	h := visualHit(t, frame, gfx.RoleButton, "详情")
	if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	frame = visualFrame(t, d)
	visualLabel(t, frame, "current · 安装详情")
	if visualLabel(t, frame, "older").Bounds != older.Bounds || visualLabel(t, frame, "legacy").Bounds != legacy.Bounds {
		t.Fatal("展开详情改变了邻近版本卡片的位置")
	}
	if err := d.Resize(360, 640); err != nil {
		t.Fatal(err)
	}
	frame = visualFrame(t, d)
	if visualLabel(t, frame, "older").Bounds.Y <= visualLabel(t, frame, "current").Bounds.Y {
		t.Fatal("窄窗口未切换为单列")
	}
}

// 卡片精致化三件套的判据：
//   - 选定卡徽标只剩两个字"当前"（行为口径没变：仍代表下次启动版）；
//   - 体量走远端快照里后端算好的 InstallSizeText，没事实的那版整件不画；
//   - 形态徽标按 spec 声明判定：zip/bareExe 便携上屏，nsis 安装器不画。
func TestLocalVersionCardShowsSizeAndForm(t *testing.T) {
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	m := &Model{}
	m.remote = map[string]*remoteVersionsState{
		"airsnip": {RemoteVersions: RemoteVersions{Rows: []VersionRow{
			{Version: "1.1.2", Installed: true, InstallSizeText: "约 3.0 KiB · 2 个文件"},
		}}},
	}
	panel := HostedVersionPanel{Load: func(string) ([]LocalVersionRow, error) {
		return []LocalVersionRow{{Version: "1.1.2", Selected: true}, {Version: "1.0.0"}}, nil
	}}
	d := visualDriver(t, NewShell(), func(c ui.C) { panel.View(c, "airsnip", m) })
	frame := visualFrame(t, d)
	visualLabel(t, frame, "当前")
	count := func(value string) int {
		n := 0
		for _, l := range frame.Labels {
			if l.Value == value {
				n++
			}
		}
		return n
	}
	if n := count("约 3.0 KiB · 2 个文件"); n != 1 {
		t.Errorf("体量应只出现在有快照事实的那张卡，实际 %d 次", n)
	}
	if n := count("便携"); n != 2 {
		t.Errorf("便携是这一家的形态，两张卡都该有，实际 %d 次", n)
	}
	if n := count("下次启动所选版本"); n != 0 {
		t.Errorf("旧徽标没退场：%d 次", n)
	}
}

func TestLocalVersionCardOmitsFormForInstallerSpec(t *testing.T) {
	appdataDir := t.TempDir()
	t.Setenv("APPDATA", appdataDir)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(appdataDir, "guixu"))
	m := &Model{}
	panel := HostedVersionPanel{Load: func(string) ([]LocalVersionRow, error) {
		return []LocalVersionRow{{Version: "1.0.0"}}, nil
	}}
	// recordly 声明的是 nsis 安装器，不是便携形态 —— 不许画"便携"。
	d := visualDriver(t, NewShell(), func(c ui.C) { panel.View(c, "recordly", m) })
	frame := visualFrame(t, d)
	for _, l := range frame.Labels {
		if l.Value == "便携" {
			t.Fatal("nsis 安装器的家被标成了便携")
		}
	}
	visualLabel(t, frame, "本地已安装")
}
