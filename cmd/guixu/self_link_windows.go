//go:build windows

package main

import (
	"os"

	"guixu/internal/platform/windows/desktoplink"
	"guixu/internal/ui"
)

// wireSelfLink 给设置页接"归墟自己的桌面快捷方式"：已有同名链就改指当前 exe，
// 没有就新建（不覆盖非快捷方式条目 —— 闸在 desktoplink 里）。
func wireSelfLink(p *ui.SettingsPanel) {
	p.OnEnsureSelfLink = func() (string, error) {
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return desktoplink.Ensure("归墟", exe)
	}
}
