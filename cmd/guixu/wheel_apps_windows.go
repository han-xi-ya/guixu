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
	"guixu/internal/platform/windows/systemtools"
	"guixu/internal/spec"
	"guixu/internal/systemtool"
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

// wheelWindowRestorer 由装配层注入（主窗口就绪后）：恢复并显示主窗口，不切换当前页。
var wheelWindowRestorer func()

func setWheelWindowRestorer(fn func()) { wheelWindowRestorer = fn }

const wheelWindowLabel = "打开归墟"

func wheelAppCatalog(root string) []wheelApp {
	var apps []wheelApp
	process := engine.LocalProcess{OwnRoot: root}
	for _, s := range spec.All() {
		// 无驻留形态与专属控制台形态同形：轮盘点击=启动，起不起来的东西不列。
		// Hidden 的家（内置副本的落位登记）也不列——它的操作面在专属功能页，
		// 条目由 featurePages 名录给，轮盘里不许出现第二个入口。
		if s.Hidden || s.Process.SessionOwned || s.Process.Headless || s.Process.Exe == "" {
			continue
		}
		id, quick := s.ID, s.QuickVerb
		apps = append(apps, wheelApp{id, s.NameCN, func() error {
			// 声明了快捷动作（如截图）：点击=直接触发，实例不在场先冷启动。
			// 这类软件是"常驻后台 + 命令触发"，"启动"本身不是机主要结果，
			// 且截图（含顺手拉起）已完全覆盖启动，故不再单列启动条目。
			// pid=0：两家都是单实例锁，在场只可能有一个 daemon，不限属主
			// 正好命中机主自己起的那份（ExternalInstances 语义）。
			if quick != "" {
				if r := process.Trigger(s, quick, 0); !r.OK() {
					return fmt.Errorf("%s", r.String())
				}
				return nil
			}
			return process.Start(id, "")
		}})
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
	features := make([]wheelApp, 0, len(featurePages)+1)
	features = append(features, wheelApp{spec.WheelWindow, wheelWindowLabel, func() error {
		if wheelWindowRestorer == nil {
			return errors.New("主窗口尚未就绪")
		}
		wheelWindowRestorer()
		return nil
	}})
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
	apps = append(features, apps...)
	for tool := range systemtool.Catalog() {
		apps = append(apps, wheelApp{tool.ShortcutID(), tool.Name, func() error {
			return systemtools.Open(tool.ID)
		}})
	}
	return apps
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
