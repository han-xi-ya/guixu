package ui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
)

// hostedDirStat 缓存一个目录的体量统计，避免每帧重走大目录（OpenIDEA/Paseo 有上万文件）。
type hostedDirStat struct {
	bytes int64
	files int
}

// hostedDataTab 是托管页第三页签的名字（仅当该家已声明数据目录时出现）。
const hostedDataTab = "数据目录"

// HostedDataDir 是一家托管软件的一个数据目录：绝对路径 + 人话标签（如"主数据"）。
type HostedDataDir struct {
	Path  string
	Label string
}

// SetHostedDataDirs 注入"某家已声明的数据目录列表"解析器（装配层算路径，界面只搬运）。
// 返回空切片表示这家没有已声明的数据目录 → 不显示「数据目录」页签。
func (m *Model) SetHostedDataDirs(fn func(id string) []HostedDataDir) { m.hostedDataDirs = fn }

// SetHostedDataDescribe 注入"某家数据目录里某个相对路径条目是干什么的"说明器（装配层给，
// 界面不认识具体软件）。rel 相对所属数据目录根、斜杠分隔；返回空串表示无说明。
func (m *Model) SetHostedDataDescribe(fn func(id, rel string) string) { m.hostedDataDescribe = fn }

// hostedDataDirTab 逐个数据目录画一节（页头 + 树），末尾统一显示操作反馈。
func (m *Model) hostedDataDirTab(c ui.C, id string, dirs []HostedDataDir) {
	if m.hostedDataExpanded == nil {
		m.hostedDataExpanded = map[string]bool{}
	}
	for _, dd := range dirs {
		m.hostedDataSection(c, id, dd)
	}
	if m.hostedDataNote != "" {
		ui.Text(c, m.hostedDataNote).Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
	}
}

// hostedDataSection 画一个数据目录：标题行（标签 + 打开目录/复制路径）、路径行（路径 + 体量），
// 下面是 ├─/└─ 树（顶层文件直接列出、子目录默认收起、每条目带用途）。
func (m *Model) hostedDataSection(c ui.C, id string, dd HostedDataDir) {
	bytes, files := m.dirStat(dd.Path)
	panelCard(c.Key("data-" + dd.Label)).Children(func() {
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, dd.Label).FontSize(c.Theme().Metrics.ScaledText(15)).Bold()
			ui.Spacer(c).Grow(1)
			if m.OnOpenHostedDir != nil {
				if button(c.Key("data-open:"+dd.Path), "打开目录", buttonInline).Outline().Clicked() {
					m.hostedDataNote = actionResult(m.OnOpenHostedDir(dd.Path), "已请求打开该目录")
				}
			}
			if button(c.Key("data-copy:"+dd.Path), "复制路径", buttonInline).Ghost().Clicked() {
				m.hostedDataNote = actionResult(ui.SetClipboardText(dd.Path), "路径已复制")
			}
		})
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, dd.Path).Mono().Grow(1).Ellipsis()
			if files > 0 {
				chip(c, humanBytes(bytes), false)
				chip(c, fmt.Sprintf("%d 个文件", files), false)
			} else {
				ui.Text(c, "目录为空，或尚未生成（启动过该软件后再看）").Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
			}
		})
		entries, err := os.ReadDir(dd.Path)
		if err != nil {
			ui.Wrap(c, "读不到该目录（可能还没启动过该软件，或权限不足）。").Muted()
			return
		}
		m.hostedDataTree(c, id, dd.Path, dd.Path, entries, 0)
	})
}

// hostedDataTree 递归一层：目录行可展开（默认收起）、文件行直接列出；目录排前、文件随后，
// 都用 ├─/└─ 连线，每行带用途说明与右对齐的体量/动作。
func (m *Model) hostedDataTree(c ui.C, id, root, dir string, entries []fs.DirEntry, depth int) {
	var dirs, files []fs.DirEntry
	for _, e := range entries {
		switch {
		case e.IsDir():
			dirs = append(dirs, e)
		case e.Type().IsRegular():
			files = append(files, e)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return dirs[i].Name() < dirs[j].Name() })
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	all := append(append([]fs.DirEntry{}, dirs...), files...)
	for i, e := range all {
		full := filepath.Join(dir, e.Name())
		rel, err := filepath.Rel(root, full)
		if err != nil {
			rel = e.Name()
		}
		purpose := ""
		if m.hostedDataDescribe != nil {
			purpose = m.hostedDataDescribe(id, filepath.ToSlash(rel))
		}
		branch := strings.Repeat("│   ", depth)
		if i == len(all)-1 {
			branch += "└─"
		} else {
			branch += "├─"
		}
		if e.IsDir() {
			dbytes, dcount := m.dirStat(full)
			expanded := m.hostedDataExpanded[full]
			m.hostedDataRow(c, branch, e.Name()+"\\", purpose, true, dbytes, dcount, func() {
				if button(c.Key("dxp:"+full), expandLabel(expanded), buttonInline).Ghost().Clicked() {
					m.hostedDataExpanded[full] = !expanded
				}
				if m.OnOpenHostedDir != nil && button(c.Key("dop:"+full), "打开", buttonInline).Ghost().Clicked() {
					m.hostedDataNote = actionResult(m.OnOpenHostedDir(full), "已请求打开该目录")
				}
				if button(c.Key("dcp:"+full), "复制", buttonInline).Ghost().Clicked() {
					m.hostedDataNote = actionResult(ui.SetClipboardText(full), "路径已复制")
				}
			})
			if expanded {
				if sub, err := os.ReadDir(full); err == nil {
					m.hostedDataTree(c, id, root, full, sub, depth+1)
				}
			}
		} else {
			var sz int64
			if info, err := e.Info(); err == nil {
				sz = info.Size()
			}
			m.hostedDataRow(c, branch, e.Name(), purpose, false, sz, 1, func() {
				if button(c.Key("fcp:"+full), "复制路径", buttonInline).Ghost().Clicked() {
					m.hostedDataNote = actionResult(ui.SetClipboardText(full), "路径已复制")
				}
			})
		}
	}
}

// hostedDataRow 一行：连线 + 名（目录强调 chip / 文件等宽）+ 用途（占位撑开）+ 体量 + 动作（右对齐）。
func (m *Model) hostedDataRow(c ui.C, branch, name, purpose string, isDir bool, bytes int64, files int, actions func()) {
	tk := tokensFor(*c.Theme())
	row := ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).PadY(2)
	row = row.Hover(ui.Look{}.Background(tk.RowHover))
	row.Children(func() {
		ui.Text(c, branch).Muted()
		if isDir {
			chip(c, name, true)
		} else {
			ui.Text(c, name).Mono().Color(tk.RowText).Ellipsis()
		}
		if purpose != "" {
			ui.Text(c, purpose).Muted().FontSize(c.Theme().Metrics.ScaledText(font12)).Grow(1).Ellipsis()
		} else {
			ui.Spacer(c).Grow(1)
		}
		if isDir {
			chip(c, humanBytes(bytes), false)
			if files > 0 {
				chip(c, fmt.Sprintf("%d 个文件", files), false)
			}
		} else {
			ui.Text(c, humanBytes(bytes)).Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
		}
		actions()
	})
}

func expandLabel(open bool) string {
	if open {
		return "收起"
	}
	return "展开"
}

func actionResult(err error, ok string) string {
	if err != nil {
		return "操作失败：" + err.Error()
	}
	return ok
}

// dirStat 带 3 秒 TTL 的目录体量缓存：大目录（OpenIDEA 2 万文件）不逐帧重走。
func (m *Model) dirStat(dir string) (int64, int) {
	if m.hostedDataSizes == nil {
		m.hostedDataSizes = map[string]hostedDirStat{}
	}
	if time.Since(m.hostedDataSizesAt) > 3*time.Second {
		m.hostedDataSizes = map[string]hostedDirStat{}
		m.hostedDataSizesAt = time.Now()
	}
	if st, ok := m.hostedDataSizes[dir]; ok {
		return st.bytes, st.files
	}
	b, f := dirSizeFiles(dir)
	m.hostedDataSizes[dir] = hostedDirStat{bytes: b, files: f}
	return b, f
}

// dirSizeFiles 统计目录内常规文件的总字节与个数（不跟随符号链接；够用即可）。
func dirSizeFiles(dir string) (int64, int) {
	var bytes int64
	var files int
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, e := d.Info(); e == nil && info.Mode().IsRegular() {
			bytes += info.Size()
			files++
		}
		return nil
	})
	return bytes, files
}
