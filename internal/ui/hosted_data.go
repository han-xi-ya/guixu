package ui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vivaui/viva/ui"
)

// hostedDataTab 是托管页第三页签的名字（仅当该家已声明数据目录时出现）。
const hostedDataTab = "数据目录"

// SetHostedDataDir 注入"某家已声明数据目录的绝对路径"解析器（装配层算路径，界面只搬运）。
// 返回空串表示这家没有已声明的数据目录 → 不显示「数据目录」页签。
func (m *Model) SetHostedDataDir(fn func(id string) string) { m.hostedDataDir = fn }

// hostedDataDirTab 画一家托管软件的数据目录树：目录级为主、可展开；文件折叠在"N 个"下。
// 根路径由装配层注入（m.hostedDataDir），打开走 m.OnOpenHostedDir，复制走剪贴板。
func (m *Model) hostedDataDirTab(c ui.C, id, dir string) {
	if m.hostedDataExpanded == nil {
		m.hostedDataExpanded = map[string]bool{}
	}
	bytes, files := dirSizeFiles(dir)
	panelCard(c.Key("data-head")).Children(func() {
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, dir).Mono().Grow(1).Ellipsis()
			if m.OnOpenHostedDir != nil {
				if button(c.Key("data-open"), "打开", buttonInline).Outline().Clicked() {
					m.hostedDataNote = actionResult(m.OnOpenHostedDir(dir), "已请求打开该目录")
				}
			}
			if button(c.Key("data-copy"), "复制路径", buttonInline).Ghost().Clicked() {
				m.hostedDataNote = actionResult(ui.SetClipboardText(dir), "路径已复制")
			}
		})
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			if files == 0 {
				ui.Text(c, "目录为空，或尚未生成（启动过该软件后再看）").Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
			} else {
				chip(c, humanBytes(bytes), false)
				chip(c, fmt.Sprintf("%d 个文件", files), false)
			}
		})
		if m.hostedDataNote != "" {
			ui.Text(c, m.hostedDataNote).Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
		}
	})
	entries, err := os.ReadDir(dir)
	if err != nil {
		ui.Wrap(c, "读不到该目录（可能还没启动过该软件，或权限不足）。").Muted()
		return
	}
	m.hostedDataTree(c, dir, entries, 0)
}

// hostedDataTree 递归画一层：子目录为可展开行，文件收进"文件 N 个"折叠块。
func (m *Model) hostedDataTree(c ui.C, dir string, entries []fs.DirEntry, depth int) {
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
	indent := strings.Repeat("    ", depth)
	for _, d := range dirs {
		full := filepath.Join(dir, d.Name())
		bytes, count := dirSizeFiles(full)
		expanded := m.hostedDataExpanded[full]
		row := StorageTreeRow{Branch: indent + "▸", Name: d.Name() + "\\", Bytes: bytes, Files: int64(count), Measured: count > 0}
		row.Draw(c, func() {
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
				m.hostedDataTree(c, full, sub, depth+1)
			}
		}
	}
	if len(files) > 0 {
		key := dir + "\x00files"
		show := m.hostedDataExpanded[key]
		ui.Row(c).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			ui.Text(c, indent+"文件").Muted().FontSize(c.Theme().Metrics.ScaledText(font12))
			if button(c.Key("ftg:"+key), fmt.Sprintf("%s %d 个", expandLabel(show), len(files)), buttonInline).Ghost().Clicked() {
				m.hostedDataExpanded[key] = !show
			}
		})
		if show {
			for _, f := range files {
				full := filepath.Join(dir, f.Name())
				var sz int64
				if info, err := f.Info(); err == nil {
					sz = info.Size()
				}
				row := StorageTreeRow{Branch: indent + "   ", Name: f.Name(), Bytes: sz, Files: 1, Measured: true}
				row.Draw(c, func() {
					if button(c.Key("fcp:"+full), "复制路径", buttonInline).Ghost().Clicked() {
						m.hostedDataNote = actionResult(ui.SetClipboardText(full), "路径已复制")
					}
				})
			}
		}
	}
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
