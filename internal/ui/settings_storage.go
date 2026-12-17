package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/spec"
)

type storageSettings struct {
	StorageInvalidate                                   func()
	storageLoaded                                       bool
	binding, bindingError, bindEdit, bindMode, bindNote string
	usage                                               <-chan storageReport
	report                                              storageReport
	versionsExpanded, dataExpanded                      bool
}

func (p *SettingsPanel) readBinding() {
	target, err := dataroot.Binding()
	p.binding, p.bindingError = target, ""
	if err != nil {
		p.bindingError = err.Error()
	}
}

func (p *SettingsPanel) storageManagement(c ui.C) {
	root := p.Root()
	if !p.storageLoaded {
		p.storageLoaded = true
		p.readBinding()
		p.startUsage(root)
	}
	if p.bindingError != "" {
		ui.Wrap(c, "读取绑定声明失败："+p.bindingError).Color(c.Theme().Danger)
		if button(c, "重读声明", buttonInline).Clicked() {
			p.readBinding()
		}
	} else if p.binding != "" {
		ui.Wrap(c, "下次启动使用绑定目录："+p.binding)
	} else {
		ui.Wrap(c, "默认使用程序 exe 同级自动创建的 guixudata\\；绑定新目录后下次启动生效（旧家数据请自行搬放，归墟不代搬）。").Muted()
	}
	if p.bindMode == "" {
		if button(c, "更改位置…", buttonToolbar).Outline().Clicked() {
			p.bindMode, p.bindEdit = "bind", root
		}
		if p.binding != "" && button(c, "恢复默认位置…", buttonToolbar).Outline().Clicked() {
			p.bindMode = "clear"
		}
	} else {
		ui.Wrap(c, "只更改下次启动的数据目录，不会移动、复制或删除现有文件。")
		label := "确认恢复默认位置"
		target := ""
		if p.bindMode == "bind" {
			ui.TextField(c.Key("storage-target"), &p.bindEdit, "新数据目录", "输入完整绝对路径")
			label, target = "确认绑定", strings.TrimSpace(p.bindEdit)
		}
		if button(c, label, buttonToolbar).Clicked() {
			if p.bindMode == "bind" && target == "" {
				p.bindNote = "请输入新数据目录。"
			} else if err := dataroot.SetBinding(target); err != nil {
				p.bindNote = "修改失败：" + err.Error()
			} else {
				p.bindMode = ""
				p.bindNote = "绑定声明已更新，重启后生效。"
				p.readBinding()
			}
		}
		if button(c, "取消", buttonInline).Clicked() {
			p.bindMode, p.bindNote = "", ""
		}
	}
	if p.bindNote != "" {
		ui.Wrap(c, p.bindNote)
	}
	ui.Divider(c)
	select {
	case rr := <-p.usage:
		p.report, p.usage = rr, nil
	default:
	}
	r := &p.report
	// 标题行：抬头 + 重新测量 + 测量时间（机主裁定全放顶上）。重测不清屏——旧结果
	// 继续画树，只在行尾挂"测量中…"；否则整树闪一下换成一行提示，看着像崩了。
	ui.Flow(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		ui.Text(c, "数据目录一览").Bold()
		if button(c, "重新测量", buttonInline).Clicked() {
			p.startUsage(root)
		}
		if !r.at.IsZero() {
			ui.Text(c, "测量于 "+r.at.Format("2006-01-02 15:04:05")).Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
		}
		if p.usage != nil {
			ui.Text(c, "测量中…").Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
		}
	})
	if len(r.rows) == 0 && p.usage != nil {
		ui.Wrap(c, "正在测量各级目录（15 秒预算）…").Muted()
		return
	}
	if r.err != nil {
		ui.Wrap(c, "占用测量失败："+r.err.Error()).Color(c.Theme().Danger)
		return
	}
	total := storageUsage{}
	for _, row := range r.rows {
		total.bytes += row.bytes
		total.files += row.files
		total.partial = total.partial || row.partial
	}
	// 根行：全路径 + 总量 + 打开。
	dirRow(c, p, "", root, root+"\\", "归墟的家：账本、落位、缓存都在这", total, len(r.rows) > 0, nil)
	shown := map[string]bool{"": true}
	names := make([]string, 0, len(storageDirs)+len(r.rows))
	for _, d := range storageDirs {
		names = append(names, d.name)
	}
	for _, row := range r.rows {
		if isRetired(row.name) {
			continue // 退役制目录：盘上就算还留着，树上也不画
		}
		if _, known := dirIntent(row.name); !known {
			names = append(names, row.name)
		}
	}
	for i, name := range names {
		if shown[name] {
			continue
		}
		shown[name] = true
		usage, measured := storageSizeOf(r.rows, name)
		last := i == len(names)-1
		glyph := "├─ "
		if last {
			glyph = "└─ "
		}
		intent := dirIntentOr(name)
		var expand *bool
		switch name {
		case "versions":
			if measured && usage.bytes > 0 {
				expand = &p.versionsExpanded
			}
		case dataroot.DataDirName:
			expand = &p.dataExpanded
		}
		dirRow(c, p, glyph, filepath.Join(root, name), name+"\\", intent, usage, measured, expand)
		if expand == nil || !*expand {
			continue
		}
		if name == dataroot.DataDirName {
			dirs := append([]struct{ name, intent string }{}, featureDataDirs[:]...)
			for _, hosted := range spec.All() {
				if hosted.Quirks.SharedProfile == "" {
					continue
				}
				if _, ok := storageSizeOf(r.data, hosted.ID); ok {
					dirs = append(dirs, struct{ name, intent string }{hosted.ID, hosted.NameCN + " 各版本共用资料（含凭据库）"})
				}
			}
			for j, d := range dirs {
				child := "│   ├─"
				if j == len(dirs)-1 {
					child = "│   └─"
				}
				u, ok := storageSizeOf(r.data, d.name)
				dirRow(c, p, child, dataroot.FeatureDataDirIn(root, d.name), d.name+"\\", d.intent, u, ok, nil)
			}
		} else {
			for j, app := range r.software {
				child := "│   ├─"
				if j == len(r.software)-1 {
					child = "│   └─"
				}
				dirRow(c, p, child, filepath.Join(root, "versions", app.name), app.name+"\\",
					"版本："+strings.Join(app.versions, "、"), app.storageUsage, true, nil)
			}
			if len(r.software) == 0 {
				ui.Wrap(c, "│   （还没装任何托管软件）").Muted()
			}
		}
	}
}

// chip 按 §4.1 单源 badge 同款配方画色块：strong 档走主色软底（目录名/路径这类
// 行内主角），普通档走 Hover 底（大小、数量这类配角）。只加底色，不动字号字重纪律。
func chip(c ui.C, label string, strong bool) ui.Box {
	t := c.Theme()
	fg, bg := t.Foreground, t.Hover
	if strong {
		fg = t.Primary
		bg = t.Primary.WithAlpha(0.10).Over(t.Card)
	}
	return ui.Text(c, label).FontSize(t.Metrics.ScaledText(font11)).Weight(gfx.WeightMedium).
		Color(fg).Background(bg).PadX(space8).PadY(2).Radius(radius6)
}

// StorageTreeRow draws the compact path, measurement, purpose and actions of a storage tree entry.
type StorageTreeRow struct {
	Branch, Name, Purpose string
	Bytes, Files          int64
	Measured, Partial     bool
}

func (r StorageTreeRow) Draw(c ui.C, actions func()) {
	ui.Flow(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
		if r.Branch != "" {
			ui.Text(c, r.Branch).Muted()
		}
		chip(c, r.Name, true).Ellipsis()
		if r.Measured {
			prefix := ""
			if r.Partial {
				prefix = "≥"
			}
			chip(c, prefix+humanBytes(r.Bytes), false)
			chip(c, fmt.Sprintf("%s%d 个文件", prefix, r.Files), false)
		} else {
			ui.Text(c, "空").Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
		}
		if r.Purpose != "" {
			ui.Text(c, r.Purpose).Muted().FontSize(c.Theme().Metrics.ScaledText(font12)).Ellipsis()
		}
		actions()
	})
}

func dirRow(c ui.C, p *SettingsPanel, glyph, path, name, intent string, usage storageUsage, measured bool, expand *bool) {
	row := StorageTreeRow{Branch: glyph, Name: name, Purpose: intent, Bytes: usage.bytes, Files: usage.files, Measured: measured, Partial: usage.partial}
	row.Draw(c, func() {
		if expand != nil {
			label := "展开"
			if *expand {
				label = "收起"
			}
			if button(c.Key("expand:"+path), label, buttonInline).Clicked() {
				*expand = !*expand
			}
		}
		if measured && p.OnOpenDataDir != nil {
			if button(c.Key("open:"+path), "打开", buttonInline).Clicked() {
				if err := p.OnOpenDataDir(path); err != nil {
					p.note = "打开目录失败：" + err.Error()
				} else {
					p.note = "已请求打开 " + path
				}
			}
		}
	})
}

// storageDirs 是目录契约表：树里的固定顺序 + 每一格的人话说明。
// 新目录进契约必须同时在这里登记——没登记的树上会写"用途未登记"。
var storageDirs = [...]struct{ name, intent string }{
	{"versions", "托管软件落位（软件/版本两层）；起停卸载都在托管页，别手删"},
	{"state", "账本 guixu.json + 偏好——唯一事实源，删了归墟就失忆"},
	{"cache", "上游清单与安装器缓存；删了无害，会重新生成"},
	{dataroot.DataDirName, "功能与托管软件共用资料；不会随版本卸载删除"},
	{"backups", "export-ledger 导出的账本快照（防丢）"},
	{"logs", "归墟运行日志，一天一份"},
	{"runtime", "单实例锁等现场；运行期间别动"},
}

var featureDataDirs = [...]struct{ name, intent string }{
	{spec.AppPiik, "Piik 本机服务的配置与日志"},
	{spec.FeatureWechat, "微信 ClawBot 受管附件（账号在 state\\wechat.json）"},
	{spec.FeatureFileshare, "局域网快传的默认分享根目录与收件夹（inbox）；删了会丢访客投来的文件"},
}

func storageSizeOf(rows []storageUsage, name string) (storageUsage, bool) {
	for _, row := range rows {
		if strings.EqualFold(row.name, name) {
			return row, true
		}
	}
	return storageUsage{name: name}, false
}

// retiredDirs 是退役制的目录名：树上彻底不画（不是"未登记"，是不存在）。
// archives/ 属归档制遗迹，2026-12-11 随 heukms 迁托管一并退役。
var retiredDirs = [...]string{"archives"}

func isRetired(name string) bool {
	for _, r := range retiredDirs {
		if strings.EqualFold(r, name) {
			return true
		}
	}
	return false
}

func dirIntent(name string) (string, bool) {
	for _, d := range storageDirs {
		if strings.EqualFold(d.name, name) {
			return d.intent, true
		}
	}
	return "", false
}

func dirIntentOr(name string) string {
	if intent, ok := dirIntent(name); ok {
		return intent
	}
	return "用途未登记——先弄清是什么再动它"
}

func usageText(u storageUsage) string {
	prefix := ""
	if u.partial {
		prefix = "≥ "
	}
	return fmt.Sprintf("%s%s · %s%d 个文件", prefix, humanBytes(u.bytes), prefix, u.files)
}

func (p *SettingsPanel) startUsage(root string) {
	ch := make(chan storageReport, 1)
	p.usage = ch
	invalidate := p.StorageInvalidate
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ch <- measureStorage(ctx, root)
		if invalidate != nil {
			invalidate()
		}
	}()
}
