package main

import (
	"fmt"
	"os"
	"path/filepath"

	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/mcpwizard"
	"guixu/internal/spec"
)

// mcpAttachControls 给"自带 MCP 服务形态"的托管软件（spec.MCP 非空）画一张
// 接入卡：把落位里的 MCP 可执行文件一键写进各 AI 客户端的 mcpServers。
//
// 差异只在数据（哪家有 MCP、键名、参数由 spec 给），这张卡对所有带 MCP 的家通用，
// 不认识任何具体软件名（红线 F7）。路径解析走归墟自己的账本+落位（生效版本 →
// InstalledPath → 拼 MCP.Exe），落位里没有就如实报错，不猜（红线 A2）。
func mcpAttachControls(s spec.Spec) func(vivaui.C) {
	type row struct {
		id, name, path  string
		found, attached bool
	}
	var (
		loaded     bool
		exe        string
		resolveErr error
		rows       []row
		note       string
	)
	sv := mcpwizard.ServerSpec{Name: s.MCP.Name, Args: s.MCP.Args}
	resolve := func() {
		v, err := (engine.LocalProcess{}).ActiveVersion(s.ID)
		if err != nil {
			resolveErr = fmt.Errorf("没有生效版本：%w", err)
			return
		}
		dir, err := (engine.OwnCatalog{Root: dataroot.Root()}).InstalledPath(s.ID, v)
		if err != nil {
			resolveErr = err
			return
		}
		p := filepath.Join(dir, s.MCP.Exe)
		if fi, serr := os.Stat(p); serr != nil || fi.IsDir() {
			resolveErr = fmt.Errorf("生效版本 %s 的落位里没有 %s", v, s.MCP.Exe)
			return
		}
		exe, resolveErr = p, nil
	}
	refresh := func() {
		rows = rows[:0]
		for _, c := range mcpwizard.Clients() {
			found, attached, path, _ := mcpwizard.Inspect(c.ID, sv, exe)
			rows = append(rows, row{id: c.ID, name: c.Name, path: path, found: found, attached: attached})
		}
	}
	act := func(id string, kind string) {
		var (
			n   string
			err error
		)
		if kind == "取消" {
			n, err = mcpwizard.DetachServer(id, sv, exe)
		} else {
			n, err = mcpwizard.AttachServer(id, sv, exe)
		}
		if err != nil {
			note = err.Error()
		} else {
			note = n
		}
		refresh()
	}
	return func(c vivaui.C) {
		if !loaded {
			resolve()
			if resolveErr == nil {
				refresh()
			}
			loaded = true
		}
		managementSection(c, "接入 AI 客户端", func() {
			if resolveErr != nil {
				vivaui.Wrap(c, "无法接入："+resolveErr.Error())
				if vivaui.Button(c.Key("mcp-recheck"), "重新检测").Outline().Clicked() {
					loaded = false
					note = ""
				}
				return
			}
			// 一家一行：按钮即状态（接入=未接，取消接入=已接），不叠徽章不贴路径；
			// 未安装的客户端不占行——全貌在设置「AI 接入」页。
			for _, r := range rows {
				if !r.found {
					continue
				}
				line := c.Key("mcp-" + r.id)
				vivaui.Row(line).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
					vivaui.Text(line, r.name).Width(96)
					if r.attached {
						if vivaui.Button(line.Key("detach"), "取消接入").DestructiveOutline().Clicked() {
							act(r.id, "取消")
						}
					} else if vivaui.Button(line.Key("attach"), "接入").Clicked() {
						act(r.id, "接入")
					}
				})
			}
			if note != "" {
				vivaui.Wrap(c, note)
			}
			vivaui.Wrap(c, "接入后需重启对应客户端才加载新工具。").Muted()
		})
	}
}
