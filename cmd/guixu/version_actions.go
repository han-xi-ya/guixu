package main

import (
	"github.com/vivaui/viva/app"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/ui"
)

func wireVersionActions(m *ui.Model, inv *app.Invalidator) {
	m.SetVersionActions(ui.VersionActions{
		OpenRelease: procexec.OpenRelease,
		Run: func(id, version string, uninstall bool, transfer *ui.DownloadProgress, done func(error)) {
			go func() {
				var err error
				if uninstall {
					_, err = engine.UninstallSlot(dataroot.Root()).Uninstall(id, version, id+"@"+version)
				} else {
					host := engine.DefaultHost()
					host.DownloadContext = transfer.Context()
					host.OnDownload = func(done, total int64) {
						if transfer.Report(done, total) {
							inv.Invalidate()
						}
					}
					err = (engine.HostSlot{H: host}).Install(id, version)
				}
				if err == nil {
					refreshHostedLink(id) // 装/卸动了版本树：桌面链跟生效版本
				}
				inv.Post(func() { done(err) })
			}()
		},
	})
}
