package main

import (
	"errors"
	"github.com/vivaui/viva/ui"
	"os"
	"path/filepath"
	"strings"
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
			ui.Wrap(c, "成功导出的 tar、tar.gz 和 VHDX 会列在这里。").Muted()
			return
		}
		if ui.Button(c.Key("refresh-exports"), "刷新文件状态").Clicked() {
			for i := range rows {
				rows[i].refresh()
			}
		}
		for i := len(rows) - 1; i >= 0; i-- {
			r := &rows[i]
			k := c.Key(r.path)
			ui.Text(k, r.distro+" · "+filepath.Base(r.path)).Bold()
			ui.Wrap(k, r.path+" · "+r.status)
			if ui.Button(k.Key("reveal"), "定位导出文件").Disabled(!r.available).Clicked() {
				if err := wslRevealFile(r.path); err != nil {
					r.refresh()
					r.status = err.Error()
				}
			}
		}
	})
}
