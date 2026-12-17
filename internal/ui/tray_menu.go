package ui

// 托盘菜单自定义（2026-12-12 机主裁定：像快捷轮盘一样可配，设置里单开一页）。
// 条目模型与轮盘同源：目录条目（Feature）或本机 EXE（Path），二选一。
// 配置文件 <数据根>/state/guixu-tray.json；托盘每次弹出时现读，改完即生效。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/ui"

	"guixu/internal/spec"
	"guixu/internal/systemtool"
)

const (
	trayConfigName = "guixu-tray.json"
	maxTrayEntries = 8
)

// TrayEntry 是托盘菜单的一枚自定义条目。
type TrayEntry struct {
	Label   string `json:"label"`
	Path    string `json:"path,omitempty"`
	Feature string `json:"feature,omitempty"`
}

// TrayChoice 是添加面板里的一件目录候选。
type TrayChoice struct {
	ID    string
	Label string
}

func (a TrayEntry) key() string {
	switch {
	case a.Path != "":
		return "exe:" + strings.ToLower(filepath.Clean(a.Path))
	default:
		return "feature:" + a.Feature
	}
}

// validateTrayEntries 与轮盘同纪律：名称非空、路径/应用二选一、EXE 要绝对路径、不许重复。
// 托盘菜单不分组的：原生菜单一层装得下，分组是给环形面用的。
func validateTrayEntries(entries []TrayEntry) error {
	if len(entries) > maxTrayEntries {
		return fmt.Errorf("托盘菜单最多 %d 项", maxTrayEntries)
	}
	seen := make(map[string]bool, len(entries))
	for _, a := range entries {
		if strings.TrimSpace(a.Label) == "" {
			return errors.New("条目名称不能为空")
		}
		switch {
		case a.Feature != "" && a.Path != "":
			return errors.New("条目不能同时是目录项和 EXE：" + a.Label)
		case a.Feature != "":
		default:
			if !filepath.IsAbs(a.Path) || !strings.EqualFold(filepath.Ext(a.Path), ".exe") {
				return errors.New("无效的 EXE 路径：" + a.Label)
			}
		}
		if seen[a.key()] {
			return errors.New("条目已经在托盘菜单里：" + a.Label)
		}
		seen[a.key()] = true
	}
	return nil
}

// DefaultTrayEntries 是首次运行的预置：六张常用自研功能页（机主 2026-12-14 钦定）。
func DefaultTrayEntries() []TrayEntry {
	return []TrayEntry{
		{Label: "IP 查看", Feature: spec.FeaturePublicIP},
		{Label: "Wi-Fi 密码", Feature: spec.FeatureWiFi},
		{Label: "测网速", Feature: spec.FeatureSpeedtest},
		{Label: "微信 ClawBot", Feature: spec.FeatureWechat},
		{Label: "局域网快传", Feature: spec.FeatureFileshare},
		{Label: "电脑系统信息", Feature: spec.FeatureSysInfo},
	}
}

// SeedTrayDefaults 仅当配置文件不存在时落一份默认清单（首次运行播种）。
// 用户清空清单会显式落 "[]"，不会被再次播种复活。
func SeedTrayDefaults(root string) error {
	path := filepath.Join(root, "state", trayConfigName)
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return SaveTrayEntries(root, DefaultTrayEntries())
}

// LoadTrayEntries 读托盘菜单配置；文件不存在 = 空清单，坏了如实报错（红线 A2）。
func LoadTrayEntries(root string) ([]TrayEntry, error) {
	data, err := os.ReadFile(filepath.Join(root, "state", trayConfigName))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []TrayEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("配置文件解析失败：%v", err)
	}
	if err := validateTrayEntries(entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// SaveTrayEntries 写托盘菜单配置（先校验；空清单显式落 []——
// 文件缺失=从未配置（首启播种默认），[]=机主主动清空，不再复活）。
func SaveTrayEntries(root string, entries []TrayEntry) error {
	if err := validateTrayEntries(entries); err != nil {
		return err
	}
	path := filepath.Join(root, "state", trayConfigName)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// trayMenuSection 画"托盘菜单"分区：条目清单 + 挪序/删除 + 两种添加。
func (p *SettingsPanel) trayMenuSection(c ui.C) {
	ui.Wrap(c, "右键归墟托盘图标时，这些条目排在「恢复窗口」与「退出归墟」之间；启动失败会在本页说明里如实报出来。"+
		"左键单击仍是恢复窗口。改完即存，下次弹出立即生效。").FillWidth()
	if !p.trayLoaded {
		entries, err := LoadTrayEntries(p.Root())
		p.trayEntries, p.trayLoaded = entries, true
		if err != nil {
			p.trayErr = err.Error()
		} else {
			p.trayErr = ""
		}
	}
	if p.trayErr != "" {
		ui.Wrap(c, "无法读取托盘菜单配置："+p.trayErr).Color(c.Theme().Danger).FillWidth()
		ui.Wrap(c, "修好文件或删掉它之前，本页改动会整体覆盖原配置。").Muted().FillWidth()
	}
	if len(p.trayEntries) == 0 && p.trayErr == "" {
		ui.Wrap(c, "还没有条目——用下面的按钮添加，最多 8 件。").Muted()
	}
	drop := -1
	for i := range p.trayEntries {
		e := p.trayEntries[i]
		ui.Row(c.Key("tray-e-" + e.key())).FillWidth().Gap(space8).Items(ui.Center).Children(func() {
			if systemtool.IsShortcut(e.Feature) {
				Badge(c, "系统工具", BadgeNeutral)
			} else if e.Feature != "" {
				Badge(c, "归墟应用", BadgeAccent)
			} else {
				Badge(c, "本机程序", BadgeNeutral)
			}
			if !ListLogo(c, e.Feature) {
				ui.Icon(c, desktopGlyph).Size(listLogoSize, listLogoSize).Shrink(0).Color(c.Theme().MutedForeground)
			}
			ui.Text(c, e.Label).Grow(1).Ellipsis()
			ui.Text(c, e.Path).Muted().Width(240).Ellipsis()
			up := button(c.Key("tray-up-"+e.key()), "↑", buttonInline).Outline()
			down := button(c.Key("tray-down-"+e.key()), "↓", buttonInline).Outline()
			del := button(c.Key("tray-del-"+e.key()), "删除", buttonInline).Outline()
			if i == 0 {
				up.Disabled(true)
			}
			if i == len(p.trayEntries)-1 {
				down.Disabled(true)
			}
			move := func(to int) {
				p.trayEntries[i], p.trayEntries[to] = p.trayEntries[to], p.trayEntries[i]
				p.traySave()
			}
			if up.Clicked() && i > 0 {
				move(i - 1)
			}
			if down.Clicked() && i < len(p.trayEntries)-1 {
				move(i + 1)
			}
			if del.Clicked() {
				// 不能就地删——本帧还在遍历这个切片，缩短后下一轮越界 panic
				// （windowsgui 下表现为"点删除程序直接消失"）。记下下标，循环后删。
				drop = i
			}
		})
	}
	if drop >= 0 {
		p.trayEntries = append(p.trayEntries[:drop], p.trayEntries[drop+1:]...)
		p.traySave()
	}
	ui.Divider(c)
	ui.Row(c).Gap(space8).Items(ui.Center).Children(func() {
		addApp := button(c.Key("tray-add-app"), "添加应用或系统工具", buttonInline)
		addExe := button(c.Key("tray-add-exe"), "添加本机 EXE", buttonInline)
		reset := button(c.Key("tray-reset"), "恢复默认", buttonInline)
		if !p.trayPicking {
			addApp.Outline()
		}
		reset.Outline()
		if reset.Clicked() {
			p.trayEntries = DefaultTrayEntries()
			p.trayPicking = false
			p.traySave()
		}
		if addApp.Clicked() {
			p.trayPicking = !p.trayPicking
		}
		if addExe.Clicked() && p.OnPickExe != nil && len(p.trayEntries) < maxTrayEntries {
			path, err := p.OnPickExe()
			if err != nil {
				p.trayErr = "选文件失败：" + err.Error()
			} else if path != "" {
				p.trayAdd(TrayEntry{Label: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), Path: path})
			}
		}
	})
	if p.trayPicking {
		choices := []TrayChoice(nil)
		if p.TrayCatalog != nil {
			choices = p.TrayCatalog()
		}
		taken := make(map[string]bool, len(p.trayEntries))
		for _, e := range p.trayEntries {
			taken[e.key()] = true
		}
		ui.Wrap(c, "点一件即加入（已在清单里的不再出现）：").Muted()
		tools := p.trayChoiceGroup(c, "system-tool-choices", systemtool.GroupLabel, choices, taken, true)
		apps := p.trayChoiceGroup(c, "app-choices", "归墟应用", choices, taken, false)
		if !tools && !apps {
			ui.Wrap(c, "没有可加的应用或系统工具。").Muted()
		}
	}
	if p.TrayNote != "" {
		ui.Wrap(c, p.TrayNote).Muted().FillWidth()
	}
}

func (p *SettingsPanel) trayChoiceGroup(c ui.C, key, title string, choices []TrayChoice, taken map[string]bool, system bool) bool {
	shown := false
	for _, ch := range choices {
		if systemtool.IsShortcut(ch.ID) == system && !taken["feature:"+ch.ID] {
			shown = true
			break
		}
	}
	if !shown {
		return false
	}
	ui.Text(c, title).Bold()
	ui.Flow(c.Key(key)).FillWidth().Gap(space4).Children(func() {
		for _, ch := range choices {
			if systemtool.IsShortcut(ch.ID) != system || taken["feature:"+ch.ID] {
				continue
			}
			b := button(c.Key("tray-pick-"+ch.ID), ch.Label, buttonToolbar).Outline().Gap(space8).Items(ui.Center).Children(func() {
				ListLogo(c, ch.ID)
				ui.Text(c, ch.Label)
			})
			if b.Clicked() {
				p.trayAdd(TrayEntry{Label: ch.Label, Feature: ch.ID})
				return
			}
		}
	})
	return true
}

// trayAdd 加一条并落盘；重复与超限当场拒。
func (p *SettingsPanel) trayAdd(e TrayEntry) {
	if len(p.trayEntries) >= maxTrayEntries {
		p.trayErr = "托盘菜单最多 " + fmt.Sprint(maxTrayEntries) + " 项，先删一件"
		return
	}
	for _, old := range p.trayEntries {
		if old.key() == e.key() {
			p.trayErr = "这件已经在托盘菜单里：" + old.Label
			return
		}
	}
	p.trayEntries = append(p.trayEntries, e)
	p.trayPicking = false
	p.traySave()
}

// traySave 整表落盘，成败都写行尾话术。
func (p *SettingsPanel) traySave() {
	if err := SaveTrayEntries(p.Root(), p.trayEntries); err != nil {
		p.trayErr = "保存失败：" + err.Error()
		return
	}
	p.trayErr = ""
	p.TrayNote = "已保存（" + fmt.Sprint(len(p.trayEntries)) + " 项），下次右键托盘即生效"
}
