package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	ui "github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/sysdir"
	"guixu/internal/spec"
	gxui "guixu/internal/ui"
)

type windowsPackage struct {
	id, title, family, otherFamily, channel, installURL string
}

var windowsPackages = []windowsPackage{
	{spec.PkgNanaZip, spec.PkgNanaZipTitle, "40174MouriNaruto.NanaZip_gnj4mf6z9tkrc", "", "Microsoft Store", "https://apps.microsoft.com/detail/9N8G7TSCL18R"},
	{spec.PkgEarTrumpet, spec.PkgEarTrumpetTitle, "40459File-New-Project.EarTrumpet_725pr5jq8wr8a", "40459File-New-Project.EarTrumpet_1sdd7yawvg6ne", "官方直装", "https://install.eartrumpet.app/master/EarTrumpet.Package.appinstaller"},
}

type packageSnapshot struct {
	Family, Version, AppID string
	StoreVersion           string
}

var manifestAppID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*$`)

func (s packageSnapshot) launchTarget(p windowsPackage) string {
	prefix := p.family + "!"
	if s.Version == "" || s.Family != p.family || !strings.HasPrefix(s.AppID, prefix) || !manifestAppID.MatchString(strings.TrimPrefix(s.AppID, prefix)) {
		return ""
	}
	return `shell:AppsFolder\` + s.AppID
}

// Query only the current user. Match the publisher-bound family, then intersect
// its registered Start entries with the application's displayed name.
func queryWindowsPackage(ctx context.Context, p windowsPackage) (packageSnapshot, error) {
	dir, err := sysdir.System()
	if err != nil {
		return packageSnapshot{}, err
	}
	name, _, _ := strings.Cut(p.family, "_")
	script := fmt.Sprintf(`$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new($false)
$packages=@(Get-AppxPackage -Name '%s')
$p=$packages | Where-Object PackageFamilyName -eq '%s' | Select-Object -First 1
$store=$packages | Where-Object PackageFamilyName -eq '%s' | Select-Object -First 1
$result=@{StoreVersion=[string]$store.Version}
if ($p) {
$entries=@(Get-StartApps | Where-Object { $_.AppID -like ($p.PackageFamilyName+'!*') })
$a=if ($entries.Count -eq 1) { $entries[0] } else { $entries | Where-Object Name -eq '%s' | Select-Object -First 1 }
$result.Family=$p.PackageFamilyName
$result.Version=[string]$p.Version
$result.AppID=[string]$a.AppID
}
$result | ConvertTo-Json -Compress`, name, p.family, p.otherFamily, p.title)
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return packageSnapshot{}, ctx.Err()
	}
	if err != nil {
		return packageSnapshot{}, fmt.Errorf("%w：%s", err, strings.TrimSpace(string(data)))
	}
	var s packageSnapshot
	err = json.Unmarshal(data, &s)
	return s, err
}

func windowsPackagePages(inv *vivaapp.Invalidator) []softwarePage {
	pages := make([]softwarePage, 0, len(windowsPackages))
	for _, p := range windowsPackages {
		if p.id == spec.PkgNanaZip {
			pages = append(pages, softwarePage{id: p.id, title: p.title, category: "system", view: nanaPage(inv, p)})
			continue
		}
		var tab string // 右上角标签：空为控制台，否则为版本管理。
		exitPanel := earExitPanel(inv, p)
		var job ipJob[packageSnapshot]
		var activation ipJob[string]
		var remote ipJob[string]
		var deploy ipJob[string]
		var confirm string
		var removeVersion string
		feedback := ""
		refresh := func() {
			feedback = ""
			job.start(inv.Invalidate, 20*time.Second, func(ctx context.Context) (packageSnapshot, error) {
				return queryWindowsPackage(ctx, p)
			})
		}
		view := func(c ui.C) {
			job.poll()
			activation.poll()
			remote.poll()
			inFlight := deploy.done != nil
			deploy.poll()
			if inFlight && deploy.done == nil {
				refresh()
			}
			if job.status == "" {
				refresh()
			}
			description := "按应用调节音量的托盘工具；此页检测官方直装版。"
			managementPage(c, p.id, "Windows 应用包", p.title, description, &managementTabs{
				Tab: &tab,
				// 进版本管理标签即查官方直装版本；失败仍按既有口径显示状态。
				Loader: func() {
					if remote.status == "" {
						remote.start(inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) { return earManifestVersion(ctx, p.installURL) })
					}
				},
				Lock: func() bool { return confirm != "" || removeVersion != "" },
			}, func(active string) {
				if active != gxui.VersionsTab {
					managementSection(c, "当前用户 · "+p.channel, func() {
						status := job.status
						tone := gxui.BadgeNeutral
						target := job.value.launchTarget(p)
						if target != earMainTarget {
							target = ""
						}
						if job.status == "已完成" {
							status = "当前用户未安装"
							tone = gxui.BadgeWarning
							if job.value.Version != "" {
								status = "已安装 · " + job.value.Version
								tone = gxui.BadgeAccent
								if target == "" {
									status += "（未找到开始菜单启动入口）"
								}
							}
						}
						gxui.Badge(c, status, tone)
						if job.status == "已完成" && job.value.Family == p.family {
							exitPanel(c.Key("running"), activation.done != nil || deploy.done != nil || removeVersion != "" || confirm != "")
						}
						if version := job.value.StoreVersion; version != "" {
							ui.Wrap(c, "检测到 Microsoft Store 版 "+version+"；此页仅启动官方直装版，两渠道配置独立。").Muted()
						}
						if feedback != "" {
							ui.Wrap(c, feedback)
						}
						ui.Row(c).Gap(8).Children(func() {
							if gxui.Button(c.Key("launch"), "启动已安装应用", gxui.ButtonToolbar).Disabled(target == "" || job.done != nil || activation.done != nil || deploy.done != nil || confirm != "" || removeVersion != "").Clicked() {
								activation.startWithResult(inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) {
									return dispatchPackage(ctx, p, target, queryWindowsPackage, launchPackageInExplorer)
								})
							}
							if gxui.Button(c.Key("refresh"), "重新检测", gxui.ButtonToolbar).Ghost().Disabled(activation.done != nil || job.done != nil || deploy.done != nil || removeVersion != "" || confirm != "").Clicked() {
								refresh()
							}
						})
						if activation.done != nil {
							ui.Wrap(c, "正在核对直装版入口并启动…").Muted()
						} else if activation.value != "" {
							ui.Wrap(c, activation.value)
						} else if activation.status != "" {
							ui.Wrap(c, "启动"+activation.status).Color(c.Theme().Danger)
						}
					})
					return
				}
				managementSection(c, "已安装版本", func() {
					switch {
					case job.status != "已完成":
						gxui.Badge(c, job.status, gxui.BadgeNeutral)
					case job.value.Version == "":
						gxui.Badge(c, "未安装", gxui.BadgeWarning)
						ui.Wrap(c, "当前用户未安装官方直装版。")
					default:
						gxui.Badge(c, "直装版："+job.value.Version, gxui.BadgeAccent)
					}
					if job.value.StoreVersion != "" {
						ui.Wrap(c, "商店版："+job.value.StoreVersion+"（不在此页管理）")
					}
					if removeVersion != "" {
						ui.Wrap(c, "卸载当前用户的 EarTrumpet 官方直装版 "+removeVersion+"？应用设置可能被删除，商店版不在操作范围内。")
						if gxui.Button(c.Key("cancel-remove"), "取消卸载", gxui.ButtonInline).Outline().Clicked() {
							removeVersion = ""
						} else if gxui.Button(c.Key("confirm-remove"), "确认卸载直装版", gxui.ButtonInline).DestructiveOutline().Clicked() {
							v := removeVersion
							removeVersion = ""
							deploy.startWithResult(inv.Invalidate, 3*time.Minute, func(ctx context.Context) (string, error) {
								return earRemove(ctx, p, v, earRemoveRegistered, queryWindowsPackage)
							})
						}
					} else if job.status == "已完成" && job.value.Family == p.family && job.value.Version != "" && gxui.Button(c.Key("remove"), "卸载直装版…", gxui.ButtonToolbar).DestructiveOutline().Disabled(activation.done != nil || deploy.done != nil || confirm != "").Clicked() {
						removeVersion = job.value.Version
					}
				})
				managementSection(c, "官方安装渠道", func() {
					ui.Wrap(c, "此渠道只发布当前直装版本，不提供历史版本切换。").Muted()
					if feedback != "" {
						ui.Wrap(c, feedback)
					}
					if gxui.Button(c.Key("check-official"), "检查官方直装版本", gxui.ButtonToolbar).Outline().Disabled(remote.done != nil || deploy.done != nil || confirm != "").Clicked() {
						remote.start(inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) { return earManifestVersion(ctx, p.installURL) })
					}
					if remote.value != "" {
						gxui.Badge(c, "官方直装版本："+remote.value, gxui.BadgeNeutral)
						if job.status == "已完成" && job.value.Version != "" {
							ui.Wrap(c, earComparison(job.value.Version, remote.value))
						}
					} else if remote.status != "" {
						ui.Wrap(c, remote.status)
					}
					if deploy.status != "" {
						ui.Wrap(c, deploy.status+" "+deploy.value)
					}
					if confirm != "" {
						ui.Wrap(c, "将由 Windows 下载并验证签名，为当前用户部署官方直装版 "+confirm+"。")
						if gxui.Button(c.Key("back"), "取消", gxui.ButtonInline).Outline().Clicked() {
							confirm = ""
						} else if gxui.Button(c.Key("deploy"), "确认部署", gxui.ButtonInline).Clicked() {
							target, before := confirm, job.value
							confirm = ""
							deploy.startWithResult(inv.Invalidate, 10*time.Minute, func(ctx context.Context) (string, error) {
								return earDeploy(ctx, p, before, target, earManifestBytes, queryWindowsPackage, earWindowsInstall)
							})
						}
					} else if job.status == "已完成" && earEligible(p, job.value, remote.value) && gxui.Button(c.Key("prepare"), "安装 / 升级至 "+remote.value, gxui.ButtonToolbar).Disabled(activation.done != nil || deploy.done != nil || removeVersion != "").Clicked() {
						confirm = remote.value
					}
					if gxui.Button(c.Key("install"), "打开"+p.channel+"安装入口", gxui.ButtonToolbar).Outline().Disabled(activation.done != nil || deploy.done != nil || confirm != "" || removeVersion != "").Clicked() {
						if err := procexec.OpenShell(p.installURL); err != nil {
							feedback = "打开失败：" + err.Error()
						} else {
							feedback = "已请求打开官方安装页；完成安装后请重新检测。"
						}
					}
				})
			})
		}
		pages = append(pages, softwarePage{id: p.id, title: p.title, category: "system", view: view})
	}
	return pages
}
