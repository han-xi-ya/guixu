//go:build windows

package main

import (
	"guixu/internal/platform/windows/autostart"
	"guixu/internal/ui"
)

func wireAutostart(p *ui.SettingsPanel) {
	refresh := func() {
		cmd, enabled, err := autostart.Read()
		var note string
		if err != nil {
			note = err.Error()
		}
		p.Autostart = ui.AutostartRead(cmd, enabled, note)
	}
	refresh()
	p.OnSetAutostart = func(enable bool) error {
		defer refresh()
		if enable {
			return autostart.Set()
		}
		return autostart.Disable()
	}
}
