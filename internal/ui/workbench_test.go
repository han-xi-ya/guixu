package ui

import (
	"os"
	"strings"
	"testing"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestWorkbenchManagementFilters(t *testing.T) {
	root := isolateRoot(t)
	seed(t, root, "airsnip", "1.1.2", ledger.KindFetch, true)
	if err := os.RemoveAll(dataroot.VersionDirIn(root, "airsnip", "1.1.2")); err != nil {
		t.Fatal(err)
	}
	m := NewModel()
	m.SetPresence(map[string]string{"crossdesk": "外部实例运行"})
	m.AddApplicationPage(NavItem{ID: "lookup", Label: "设备检索"})
	opened := ""
	d := workbenchDriver(t, func(c ui.C) { m.Page(c, func(id string) { opened = id }) })
	air, _ := spec.Get("airsnip")
	cross, _ := spec.Get("crossdesk")
	has := func(label string) bool {
		for _, node := range d.Accessibility() {
			if node.Label == label && node.Role == gfx.RoleButton {
				return true
			}
		}
		return false
	}
	click := func(label string) {
		t.Helper()
		for _, node := range d.Accessibility() {
			if node.Label == label && node.Role == gfx.RoleButton {
				if err := d.Click(node.Bounds.X+node.Bounds.Width/2, node.Bounds.Y+node.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				if err := d.Paint(); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("找不到按钮 %q", label)
	}
	// 默认页现在是模块目录：先切回软件管理再验管理面。
	click("软件管理")
	if !has("打开"+air.NameCN) || has("打开"+cross.NameCN) || has("设备检索") {
		t.Fatal("软件管理列表没有聚焦已托管软件")
	}
	if strings.Contains(strings.ReplaceAll(screenText(t, d), "\n", ""), air.Description) {
		t.Fatal("默认管理列表不应显示软件简介")
	}
	if has("需处理") || strings.Contains(screenText(t, d), "项待处理软件") || !strings.Contains(screenText(t, d), "不在盘上") {
		t.Fatal("软件管理应保留行内落位异常原因，不应显示需处理筛选或摘要")
	}
	click("运行中 (1)")
	if !has("打开"+cross.NameCN) || has("打开"+air.NameCN) {
		t.Fatal("运行中筛选没有区分外部实例与未运行软件")
	}
	click("已托管 (1)")
	click("模块目录")
	if has("已托管 (1)") {
		t.Fatal("宽窗模块目录仍显示管理筛选")
	}
	m.workbenchQuery = cross.ID
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if !has("打开" + cross.NameCN) {
		t.Fatal("模块目录搜索未找到当前管理筛选之外的软件")
	}
	click("清空搜索")
	if has("已托管 (1)") || !strings.Contains(screenText(t, d), categoryTitle(cross.Category)) || has("清空搜索") {
		t.Fatal("清空搜索没有返回模块目录")
	}
	m.workbenchQuery = "设备检索"
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	click("设备检索")
	if opened != "lookup" {
		t.Fatalf("工具检索跳转到了 %q", opened)
	}
	click("软件管理")
	if !has("打开"+air.NameCN) || has("打开"+cross.NameCN) || !has("已托管 (1)") {
		t.Fatal("返回软件管理未恢复原筛选和家底摘要")
	}
}

func TestWorkbenchMissingActiveVersion(t *testing.T) {
	seed(t, isolateRoot(t), "airsnip", "1.1.2", ledger.KindFetch, true)
	m := NewModel()
	m.moduleCatalogSelected = false // 行内状态在软件管理页
	d := open(t, m)
	m.own.Entries["airsnip"].ActiveVersion = ""
	m.buildRows()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screenText(t, d), "未设生效版本") {
		t.Fatal("托管软件行未显示缺少生效版本的状态")
	}
}

func TestWorkbenchCheckUpdatesClick(t *testing.T) {
	seed(t, isolateRoot(t), "airsnip", "1.1.2", ledger.KindFetch, true)
	m := NewModel()
	m.own.Entries["crossdesk"] = &ledger.OwnEntry{Versions: []string{"2.0"}}
	m.buildRows()
	calls := 0
	var report func(string, string, string)
	m.OnCheckUpdates = func(targets map[string]string, done func(string, string, string)) {
		calls++
		version, found := targets["crossdesk"]
		if len(targets) != 2 || targets["airsnip"] != m.own.Entries["airsnip"].ActiveVersion || !found || version != "" {
			t.Fatalf("检测目标不正确：%v", targets)
		}
		report = done
	}
	d := workbenchDriver(t, func(c ui.C) { m.Page(c, nil) })
	clickNode(t, d, gfx.RoleButton, "软件管理")
	clickNode(t, d, gfx.RoleButton, "运行中 (0)")
	clickNode(t, d, gfx.RoleButton, "检测更新")
	if report == nil {
		t.Fatal("没有开始检测")
	}
	report("crossdesk", "无法比较", "other")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screenText(t, d), "检测中 1/2") {
		t.Fatal("检测进度不可见")
	}
	clickNode(t, d, gfx.RoleButton, "检测更新")
	if calls != 1 {
		t.Fatal("检测中不得重入")
	}
	report("airsnip", "有新版本", "available")
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screenText(t, d), "有新版本") {
		t.Fatal("缺少完成结果")
	}
	if !strings.Contains(screenText(t, d), "可升级 1") {
		t.Fatal("检测完缺少可升级汇总")
	}
	m.own.Entries["airsnip"].ActiveVersion = "2.0"
	m.buildRows()
	if err := d.Paint(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(screenText(t, d), "有新版本") {
		t.Fatal("版本变化后仍显示旧结果")
	}
	clickNode(t, d, gfx.RoleButton, "检测更新")
	if calls != 2 {
		t.Fatal("完成后不能重新检测")
	}
}

func TestWorkbenchCheckUpdatesEmpty(t *testing.T) {
	isolateRoot(t)
	m := NewModel()
	m.OnCheckUpdates = func(map[string]string, func(string, string, string)) { t.Fatal("空集不应发起检测") }
	d := workbenchDriver(t, func(c ui.C) { m.Page(c, nil) })
	clickNode(t, d, gfx.RoleButton, "软件管理")
	clickNode(t, d, gfx.RoleButton, "检测更新")
	if !strings.Contains(screenText(t, d), "没有已托管的软件可检测更新") {
		t.Fatal("缺少空集提示")
	}
}
