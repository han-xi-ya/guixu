package main

import (
	"github.com/vivaui/viva/app"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	"guixu/internal/ui"
)

func wireVersionActions(m *ui.Model, inv *app.Invalidator) {
	m.SetVersionActions(ui.VersionActions{
		OpenRelease: procexec.OpenRelease,
		Run: func(id, version string, uninstall bool, variant spec.PackageVariant, replace bool, transfer *ui.DownloadProgress, done func(error)) {
			go func() {
				var err error
				if uninstall {
					_, err = engine.UninstallSlot(dataroot.Root()).Uninstall(id, version, id+"@"+version)
				} else {
					host := engine.DefaultHost()
					host.Variant, host.SwitchVariant = variant, replace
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
					repointHostedMCP(id)  // 客户端 MCP 登记同步跟（话术随列表刷新自然更新）
				}
				inv.Post(func() { done(err) })
			}()
		},
	})
}
