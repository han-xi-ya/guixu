package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	gxui "guixu/internal/ui"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"golang.org/x/sys/windows/registry"
)

func installerPages(inv *app.Invalidator) []softwarePage {
	var pages []softwarePage
	for _, s := range spec.InstalledElectronApps() {
		pages = append(pages, softwarePage{id: s.ID, title: s.NameCN, category: s.Category, view: installerPage(s, inv)})
	}
	return pages
}

func installedEntry(dir string, s spec.Spec) string {
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, `\\`) {
		return ""
	}
	for _, rel := range append([]string{s.Process.Exe}, s.Layout.Required...) {
		fi, err := os.Lstat(filepath.Join(dir, rel))
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return ""
		}
	}
	return filepath.Join(dir, s.Process.Exe)
}

func detectInstalledDesktop(s spec.Spec, target string) (string, error) {
	const uninstall = `Software\Microsoft\Windows\CurrentVersion\Uninstall`
	var scanErr error
	for _, hive := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
			root, err := registry.OpenKey(hive, uninstall, registry.ENUMERATE_SUB_KEYS|view)
			if err != nil {
				if !errors.Is(err, registry.ErrNotExist) {
					scanErr = err
				}
				continue
			}
			names, err := root.ReadSubKeyNames(-1)
			root.Close()
			if err != nil {
				scanErr = err
				continue
			}
			for _, name := range names {
				k, err := registry.OpenKey(hive, uninstall+`\`+name, registry.QUERY_VALUE|view)
				if err != nil {
					if !errors.Is(err, registry.ErrNotExist) {
						scanErr = err
					}
					continue
				}
				display, _, _ := k.GetStringValue("DisplayName")
				version, _, _ := k.GetStringValue("DisplayVersion")
				var dir string
				if strings.EqualFold(display, s.NameCN) && (target == "" || version == target) {
					dir, _, _ = k.GetStringValue("InstallLocation")
					if dir == "" {
						icon, _, _ := k.GetStringValue("DisplayIcon")
						if path, index, ok := strings.Cut(icon, ","); ok && index == "0" {
							icon = path
						}
						icon = strings.Trim(icon, `"`)
						if strings.EqualFold(filepath.Base(icon), s.Process.Exe) {
							dir = filepath.Dir(icon)
						}
					}
				}
				k.Close()
				if exe := installedEntry(dir, s); exe != "" && (target == "" || installerProductMatches(exe, target)) {
					return exe, nil
				}
			}
		}
	}
	if target != "" {
		if scanErr != nil {
			return "", scanErr
		}
		return "", fmt.Errorf("未找到安装记录和可执行文件均匹配 %s 的应用", target)
	}
	for _, env := range []string{"LOCALAPPDATA", "ProgramFiles", "ProgramFiles(x86)"} {
		base := os.Getenv(env)
		if env == "LOCALAPPDATA" {
			base = filepath.Join(base, "Programs")
		}
		if exe := installedEntry(filepath.Join(base, s.NameCN), s); exe != "" {
			return exe, nil
		}
	}
	return "", scanErr
}

func installerPage(s spec.Spec, inv *app.Invalidator) func(ui.C) {
	releases := installerDownloads(s, inv)
	type result struct {
		exe string
		err error
	}
	var pending chan result
	var exe, feedback string
	var tab string // 右上角标签：空为控制台，否则为版本管理。
	refresh := func() {
		exe, feedback = "", "正在检查已安装应用…"
		ch := make(chan result, 1)
		pending = ch
		go func() { p, err := detectInstalledDesktop(s, ""); ch <- result{p, err}; inv.Invalidate() }()
	}
	return func(c ui.C) {
		if feedback == "" {
			refresh()
		}
		select {
		case r := <-pending:
			pending, exe = nil, r.exe
			switch {
			case r.err != nil:
				feedback = "检测未完成：" + r.err.Error()
			case exe == "":
				feedback = "未在系统登记或标准安装目录中找到完整应用。"
			default:
				feedback = "检测到已安装应用。"
			}
		default:
		}
		managementPage(c, s.ID, "桌面应用", s.NameCN, s.Description+"。下载缓存不会自动安装。", &managementTabs{Tab: &tab}, func(active string) {
			if active != gxui.VersionsTab {
				managementSection(c, "本地应用 · "+s.NameCN, func() {
					ui.Flow(c).Gap(8).Items(ui.Center).Children(func() {
						if pending != nil {
							gxui.Badge(c, "检测中", gxui.BadgeNeutral)
						} else if exe != "" {
							gxui.Badge(c, "本机已安装", gxui.BadgeAccent)
						} else {
							gxui.Badge(c, "未检测到", gxui.BadgeWarning)
						}
					})
					ui.Wrap(c, feedback).Bold()
					if exe != "" {
						ui.Text(c, "可执行文件").Muted()
						ui.Wrap(c, exe)
					}
					ui.Row(c).Gap(8).Children(func() {
						if gxui.Button(c, "启动已安装应用", gxui.ButtonToolbar).Disabled(exe == "").Clicked() {
							if installedEntry(filepath.Dir(exe), s) != exe {
								exe, feedback = "", "安装目录已变化，请重新检测。"
							} else {
								cmd := exec.Command(exe)
								cmd.Dir = filepath.Dir(exe)
								if err := cmd.Start(); err != nil {
									feedback = "启动失败：" + err.Error()
								} else {
									feedback = fmt.Sprintf("已启动进程（PID %d）。", cmd.Process.Pid)
									cmd.Process.Release()
								}
							}
						}
						if gxui.Button(c.Key("refresh"), "重新检测", gxui.ButtonToolbar).Outline().Disabled(pending != nil).Clicked() {
							refresh()
						}
					})
				})
			}
			if active == gxui.VersionsTab {
				managementSection(c, "上游发布", func() {
					ui.Wrap(c, s.Source.Owner+"/"+s.Source.Name+" · GitHub Releases").Muted()
					releases(c.Key("installer-downloads"))
					if gxui.Button(c.Key("release"), "官方发布页", gxui.ButtonToolbar).Ghost().Clicked() {
						if err := procexec.OpenRelease(s.Source.RepositoryURL() + "/releases"); err != nil {
							feedback = "发布页打开失败：" + err.Error()
						} else {
							feedback = "已请求打开官方发布页。"
						}
					}
				})
			}
		})
	}
}
