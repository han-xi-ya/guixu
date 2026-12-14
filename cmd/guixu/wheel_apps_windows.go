package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"guixu/internal/engine"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/quickwheel"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

type wheelApp struct {
	ID, Label string
	launch    func() error
}

// wheelNavigator 由装配层注入（主窗口就绪后）：跳归墟自研功能页——先恢复
// 窗口再切页。nil = 窗口还没开，自研条目如实报错，不静默吞点击。
var wheelNavigator func(id string)

func setWheelNavigator(fn func(id string)) { wheelNavigator = fn }

func wheelAppCatalog(root string) []wheelApp {
	var apps []wheelApp
	process := engine.LocalProcess{OwnRoot: root}
	for _, s := range spec.All() {
		if s.Process.SessionOwned || s.Process.Exe == "" {
			continue
		}
		apps = append(apps, wheelApp{s.ID, s.NameCN, func() error { return process.Start(s.ID, "") }})
	}
	for _, s := range spec.InstalledElectronApps() {
		apps = append(apps, wheelApp{s.ID, s.NameCN, func() error {
			exe, err := detectInstalledDesktop(s, "")
			if err != nil {
				return err
			}
			if exe == "" {
				return fmt.Errorf("未检测到已安装的 %s", s.NameCN)
			}
			return startWheelExe(exe)
		}})
	}
	for _, p := range windowsPackages {
		apps = append(apps, wheelApp{p.id, p.title, func() error {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			s, err := queryWindowsPackage(ctx, p)
			if err != nil {
				return err
			}
			target := s.launchTarget(p)
			if target == "" {
				return fmt.Errorf("%s 未注册可启动的应用入口", p.title)
			}
			return launchPackageInExplorer(target)
		}})
	}
	// 自研功能页排最前：轮盘/托盘的「归墟应用」不只是托管软件。
	seen := make(map[string]bool, len(apps))
	for _, a := range apps {
		seen[a.ID] = true
	}
	features := make([]wheelApp, 0, len(featurePages))
	for _, fp := range featurePages {
		if seen[fp.id] {
			continue
		}
		id := fp.id
		features = append(features, wheelApp{id, fp.title, func() error {
			if wheelNavigator == nil {
				return errors.New("主窗口尚未就绪")
			}
			wheelNavigator(id)
			return nil
		}})
	}
	return append(features, apps...)
}

func startWheelExe(path string) error {
	_, err := procexec.Start(path, procexec.Options{WorkDir: filepath.Dir(path)})
	return err
}

func launchWheelEntry(entry wheelEntry, apps []wheelApp) error {
	if entry.Feature == "" {
		return startWheelExe(entry.Path)
	}
	for _, app := range apps {
		if app.ID == entry.Feature {
			return app.launch()
		}
	}
	return fmt.Errorf("旧页面入口 %q 没有独立程序，请改选归墟应用", entry.Label)
}

// wheelLogo 是条目在轮盘扇区上的美术：归墟应用用软件目录图标，本机程序留给系统
// 文件图标，两者都没有时轮盘退回通用图形。
func wheelLogo(a wheelEntry) *quickwheel.Bitmap {
	if a.Feature == "" {
		return nil
	}
	bitmap, ok := gx.LogoPixels(a.Feature)
	if !ok || bitmap.Width < 2 || bitmap.Width != bitmap.Height {
		return nil
	}
	return &quickwheel.Bitmap{Pix: bitmap.Pix, Side: bitmap.Width, Stride: bitmap.Stride}
}
