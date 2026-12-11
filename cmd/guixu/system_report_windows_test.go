package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/sysinfo"
)

// fixtureSystemReport 一份尽量填满的档案：多显卡/多显示器/多卷/多接口，用于验证分组与对齐。
func fixtureSystemReport() sysinfo.Report {
	return sysinfo.Report{
		Machine: sysinfo.MachineInfo{Hostname: "DESKTOP-FIX", Manufacturer: "LENOVO", Model: "ThinkBook 14",
			BIOSVendor: "LENOVO", BIOSVersion: "JQCN25WW", SystemSKU: "LENOVO_20XS"},
		OS:     sysinfo.OSInfo{ProductName: "Windows 11", Edition: "专业版", Version: "23H2", Build: "22631.4317", Is64Bit: true, InstallDate: "2024-01-02", Uptime: "3 天 4 小时"},
		CPU:    sysinfo.CPUInfo{Name: "Intel Core i7-13700K", Vendor: "GenuineIntel", SpeedMHz: 3400, Cores: 16, Logical: 24, Sockets: 1},
		Memory: sysinfo.MemoryInfo{TotalBytes: 32 << 30, AvailableBytes: 12 << 30, LoadPercent: 62, CommitTotal: 20 << 30, CommitLimit: 40 << 30},
		GPUs:   []sysinfo.GPUInfo{{Desc: "NVIDIA GeForce RTX 4060", Provider: "NVIDIA", DriverVersion: "31.0.15.3143", DriverDate: "2024-06-10"}, {Desc: "Intel UHD Graphics 770"}},
		Displays: []sysinfo.DisplayInfo{{Name: `\\.\DISPLAY1`, Width: 2560, Height: 1440, RefreshHz: 165, ColorBits: 8, Primary: true},
			{Name: `\\.\DISPLAY2`, Width: 1920, Height: 1080, RefreshHz: 60}},
		Volumes: []sysinfo.VolumeInfo{
			{Letter: "C:", Label: "系统", FileSystem: "NTFS", Type: "fixed", TotalBytes: 200 << 30, FreeBytes: 80 << 30},
			{Letter: "D:", FileSystem: "NTFS", Type: "fixed", TotalBytes: 1 << 30, FreeBytes: 1 << 30},
			{Letter: "Z:", Type: "network", Label: "NAS"},
		},
		Network: []sysinfo.NetInfo{
			{Name: "以太网", MAC: "00-11-22-33-44-55", MTU: 1500, Up: true, Addresses: []string{"192.168.1.10", "fe80::1"}},
			{Name: "WLAN", MTU: 1500, Addresses: []string{"10.0.0.5"}},
		},
		Errors: []string{"显示器：访问受限", "显卡：部分字段缺失"},
	}
}

func TestSystemReportGroups(t *testing.T) {
	at := time.Date(2026, 12, 10, 8, 9, 10, 0, time.Local)
	p := systemGroups(fixtureSystemReport(), at)
	want := []string{"整机", "系统", "CPU", "内存", "显卡", "显示器", "磁盘", "网络"}
	if len(p.groups) != len(want) {
		t.Fatalf("分组应为 %v，实为 %d 组：%v", want, len(p.groups), groupTitles(p))
	}
	for i, title := range want {
		if p.groups[i].title != title {
			t.Fatalf("第 %d 组应为 %s，实为 %s", i, title, p.groups[i].title)
		}
	}
	if p.headline != "DESKTOP-FIX" {
		t.Fatalf("概览主行应取计算机名，实为 %q", p.headline)
	}
	joined := strings.Join(p.facts, "\n")
	for _, want := range []string{"Windows 11 专业版", "Intel Core i7-13700K", "内存 32.00 GiB"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("概览要点缺少 %s：%s", want, joined)
		}
	}
	for _, want := range []string{"64 位", "构建 22631.4317", "已开机 3 天 4 小时"} {
		found := false
		for _, tag := range p.tags {
			found = found || tag == want
		}
		if !found {
			t.Fatalf("概览徽章缺少 %s：%v", want, p.tags)
		}
	}
	if p.collected != "采集于 2026-12-10 08:09:10" {
		t.Fatalf("采集时间应单独成行且不含其它说明，实为 %q", p.collected)
	}
	if p.warning != "显示器：访问受限；显卡：部分字段缺失" {
		t.Fatalf("告警应原样汇总，实为 %q", p.warning)
	}
	counts := map[string]int{}
	for _, g := range p.groups {
		counts[g.title] = g.count
	}
	if counts["显卡"] != 2 || counts["显示器"] != 2 || counts["磁盘"] != 3 || counts["网络"] != 2 {
		t.Fatalf("条目计数错误：%v", counts)
	}
	if !findGroup(p, "磁盘").full || !findGroup(p, "网络").full {
		t.Fatal("磁盘与网络应整行铺开")
	}
	if findGroup(p, "整机").full {
		t.Fatal("整机卡片应进栅格而不是整行")
	}
}

// TestSystemReportMissing 校验缺失值口径：采不到的一律写「未采集到」，不留空也不写 0。
func TestSystemReportMissing(t *testing.T) {
	p := systemGroups(sysinfo.Report{OS: sysinfo.OSInfo{ProductName: "Windows 11", Is64Bit: true}}, time.Now())
	text := p.text()
	if !strings.Contains(text, systemMissingValue) {
		t.Fatalf("空档案应标注未采集到：%s", text)
	}
	if p.headline != systemMissingValue {
		t.Fatalf("缺计算机名时概览主行应写未采集到，实为 %q", p.headline)
	}
	for _, title := range []string{"显卡", "显示器", "磁盘", "网络"} {
		g := findGroup(p, title)
		if len(g.rows) != 0 || !strings.Contains(text, "【"+title+"】\n"+systemMissingValue) {
			t.Fatalf("%s 组无数据时应整组标注未采集到，rows=%d", title, len(g.rows))
		}
	}
	for _, g := range p.groups {
		for _, f := range g.rows {
			if f.missing != (f.value == systemMissingValue) {
				t.Fatalf("%s/%s 缺失标记与值不一致：%+v", g.title, f.key, f)
			}
			if strings.TrimSpace(f.value) == "" || f.value == "0" {
				t.Fatalf("%s/%s 值为空或裸 0：%+v", g.title, f.key, f)
			}
		}
	}
}

// TestSystemReportCopyAlignment 校验复制文本的键值对齐：同组每行的值都从同一显示列开始。
func TestSystemReportCopyAlignment(t *testing.T) {
	p := systemGroups(fixtureSystemReport(), time.Now())
	lines := strings.Split(p.text(), "\n")
	for _, g := range p.groups {
		if len(g.rows) == 0 {
			continue
		}
		start := -1
		for i, line := range lines {
			if line == "【"+g.title+"】" {
				start = i + 1
				break
			}
		}
		if start < 0 {
			t.Fatalf("复制文本里找不到分组 %s：%s", g.title, p.text())
		}
		want := -1
		for n := range len(g.rows) {
			line, f := lines[start+n], g.rows[n]
			if !strings.HasPrefix(line, f.key) || !strings.HasSuffix(line, f.value) {
				t.Fatalf("%s 第 %d 行格式不符：%q vs %+v", g.title, n, line, f)
			}
			if col := systemDisplayWidth(line) - systemDisplayWidth(f.value); want != -1 && col != want {
				t.Fatalf("%s 值列不齐：%d vs %d（%q）", g.title, col, want, line)
			} else if want == -1 {
				want = col
			}
			if g.label+2 != want {
				t.Fatalf("%s 值列应紧随键列：%d vs %d", g.title, want, g.label+2)
			}
		}
	}
	if w := systemDisplayWidth("计算机名"); w != 8 {
		t.Fatalf("中日韩宽字符应按 2 列计，实为 %d", w)
	}
	if w := systemDisplayWidth("BIOS"); w != 4 {
		t.Fatalf("半角字符应按 1 列计，实为 %d", w)
	}
}

// TestSystemReportCopySections 校验复制文本的成行顺序：概览、采集时间、警告、分组。
func TestSystemReportCopySections(t *testing.T) {
	text := systemGroups(fixtureSystemReport(), time.Now()).text()
	var atTime, atWarn = -1, -1
	for i, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "采集于 ") {
			atTime = i
		}
		if strings.HasPrefix(line, "部分信息采集受限：") {
			atWarn = i
		}
	}
	if atTime < 0 || atWarn < 0 || atTime == atWarn {
		t.Fatalf("采集时间与警告应各占一行：%d %d\n%s", atTime, atWarn, text)
	}
	if atWarn > atTime+1 {
		t.Fatalf("警告应紧跟采集时间：%s", text)
	}
	for _, want := range []string{"【磁盘】", "【网络】", "已用 120.00 GiB / 200.00 GiB（余 80.00 GiB）", "网络卷不查询容量", "Z:", "fe80::1", "165 Hz"} {
		if !strings.Contains(text, want) {
			t.Fatalf("报告缺少 %s\n%s", want, text)
		}
	}
	if strings.Contains(text, "显示器（主）\n") || strings.Contains(text, "（主） ") {
		t.Fatalf("主显示器标记应紧跟设备名：%s", text)
	}
}

func TestSystemReportFrames(t *testing.T) {
	for _, width := range []int{400, 900} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			inv := new(app.Invalidator)
			posts := make(chan func(), 1)
			count := 0
			var copied string
			view := systemReportView(func() sysinfo.Report {
				count++
				return sysinfo.Report{OS: sysinfo.OSInfo{ProductName: "Windows 11", Is64Bit: true}, CPU: sysinfo.CPUInfo{Name: "示例处理器", Logical: 8}, Machine: sysinfo.MachineInfo{Hostname: fmt.Sprintf("设备-%d", count)}, Errors: []string{"显示器：访问受限"}}
			}, func(f func()) { posts <- f }, func(s string) error { copied = s; return nil })
			s, err := headless.Open(ui.Configure(ui.NewPage(ui.PageConfig{Invalidator: inv, View: view}), app.Config{Width: width, Height: 720}), nil, headless.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d := s.Driver()
			paint := func() {
				t.Helper()
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
			}
			collect := func() {
				t.Helper()
				paint()
				select {
				case fn := <-posts:
					fn()
				case <-time.After(time.Second):
					t.Fatal("未收到快照")
				}
				paint()
			}
			click := func(name string) {
				t.Helper()
				for _, h := range d.Snapshot().Hits {
					if h.Label == name {
						if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
							t.Fatal(err)
						}
						return
					}
				}
				t.Fatal("找不到 " + name)
			}
			collect()
			labels := func() string {
				paint()
				var b strings.Builder
				for _, l := range d.Snapshot().Labels {
					b.WriteString(l.Value)
					b.WriteString("\n")
				}
				return b.String()
			}
			top := labels()
			for _, want := range []string{"设备-1", "系统 Windows 11", "处理器 示例处理器", "64 位", "采集于", "部分信息采集受限", "整机", "计算机名", "未采集到", "重新采集", "复制报告"} {
				if !strings.Contains(top, want) {
					t.Fatalf("首屏缺少 %s：%s", want, top)
				}
			}
			if dir := os.Getenv("GUIXU_FRAME_DIR"); dir != "" {
				if err := s.Screenshot(filepath.Join(dir, fmt.Sprintf("sysinfo-%d.png", width))); err != nil {
					t.Fatal(err)
				}
			}
			// 卡片排在滚动区里：滚到底要能看到磁盘与网络，而不是只活在模型中。
			bottom := top
			for range 40 {
				_ = d.Scroll(gfx.ScrollEvent{X: float32(width) / 2, Y: 500, DeltaY: 180, Precise: true})
				bottom = labels()
				if strings.Contains(bottom, "网络") && strings.Contains(bottom, "磁盘") {
					break
				}
			}
			for _, want := range []string{"磁盘", "网络"} {
				if !strings.Contains(bottom, want) {
					t.Fatalf("滚动后看不到 %s：%s", want, bottom)
				}
			}
			// 操作钮与档案卡片同处外壳的单一滚动区：点击前先滚回顶部（按命中区判可见）。
			visible := func(name string) bool {
				for _, h := range d.Snapshot().Hits {
					if h.Label == name && h.Bounds.Height > 0 {
						return true
					}
				}
				return false
			}
			for range 40 {
				if visible("重新采集") {
					break
				}
				if err := d.Scroll(gfx.ScrollEvent{X: float32(width) / 2, Y: 500, DeltaY: -240, Precise: true}); err != nil {
					break
				}
			}
			click("重新采集")
			collect()
			click("复制报告")
			paint()
			for _, want := range []string{"设备-2", "显示器：访问受限", "【磁盘】", "【网络】", "【CPU】", systemMissingValue} {
				if !strings.Contains(copied, want) {
					t.Fatalf("报告缺少 %s", want)
				}
			}
			if !strings.Contains(labels(), "报告已复制") {
				t.Fatal("复制后没有反馈")
			}
		})
	}
}

func findGroup(p systemPage, title string) systemGroup {
	for _, g := range p.groups {
		if g.title == title {
			return g
		}
	}
	panic("没有分组 " + title)
}

func groupTitles(p systemPage) []string {
	var out []string
	for _, g := range p.groups {
		out = append(out, g.title)
	}
	return out
}
