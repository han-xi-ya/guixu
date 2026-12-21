package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/ui"
	gx "guixu/internal/ui"
)

type wslExportEntry struct {
	distro, path, status string
	available            bool
}
type wslExports []wslExportEntry

func (rows *wslExports) record(distro, path string) {
	for i, r := range *rows {
		if strings.EqualFold(r.path, path) {
			*rows = append((*rows)[:i], (*rows)[i+1:]...)
			break
		}
	}
	r := wslExportEntry{distro: distro, path: filepath.Clean(path)}
	r.refresh()
	*rows = append(*rows, r)
}

func (r *wslExportEntry) refresh() {
	info, err := os.Lstat(r.path)
	r.available = false
	switch {
	case errors.Is(err, os.ErrNotExist):
		r.status = "已移走或删除"
	case err != nil:
		r.status = "无法检查：" + err.Error()
	case !info.Mode().IsRegular():
		r.status = "不是普通文件"
	default:
		r.available = true
		r.status = "文件存在"
	}
}

func (rows wslExports) view(c ui.C) {
	managementSection(c, "本次会话的导出文件", func() {
		if len(rows) == 0 {
			ui.Wrap(c, "成功导出的 tar、tar.gz 和 VHDX 会列在这里。").Muted().FontSize(12)
			return
		}
		ui.Row(c.Key("head")).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			gx.Badge(c, fmt.Sprintf("%d 个文件", len(rows)), gx.BadgeNeutral)
			ui.Spacer(c).Grow(1)
			if gx.Button(c.Key("refresh-exports"), "刷新文件状态", gx.ButtonToolbar).Outline().Clicked() {
				for i := range rows {
					rows[i].refresh()
				}
			}
		})
		first := true
		for i := len(rows) - 1; i >= 0; i-- {
			if !first {
				ui.Divider(c).FillWidth()
			}
			first = false
			r := &rows[i]
			k := c.Key(r.path)
			ui.Column(k).FillWidth().Gap(3).PadY(6).Children(func() {
				ui.Flow(k.Key("head")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text(k, filepath.Base(r.path)).Bold()
					gx.Badge(k, r.distro, gx.BadgeNeutral)
					switch {
					case r.available:
						gx.Badge(k, "文件存在", gx.BadgeAccent)
					case strings.HasPrefix(r.status, "已移走"):
						gx.Badge(k, r.status, gx.BadgeNeutral)
					default:
						gx.Badge(k, "不可用", gx.BadgeWarning)
					}
					if gx.Button(k.Key("reveal"), "定位导出文件", gx.ButtonInline).Outline().Disabled(!r.available).Clicked() {
						if err := wslRevealFile(r.path); err != nil {
							r.refresh()
							r.status = err.Error()
						}
					}
				})
				ui.Wrap(k, r.path).FontSize(12).Muted().Mono().Ellipsis()
				if !r.available && !strings.HasPrefix(r.status, "已移走") {
					ui.Wrap(k, r.status).FontSize(12).Color(c.Theme().WarningColor())
				}
			})
		}
	})
}
