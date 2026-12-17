package main

import (
	"context"
	"fmt"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/standalone"
)

func npmCards(inv *app.Invalidator, backend npmCLI, changed func(string)) (func(ui.C, string, []cliOrigin, bool), func() bool) {
	if backend == nil {
		return nil, func() bool { return false }
	}
	type outcome struct {
		plan     npmPlan
		applying bool
		err      error
	}
	done := make(chan outcome, 1)
	messages := make(map[string]outcome)
	var busy bool
	var selected string
	var confirm *npmPlan
	begin := func(id, path string, action standalone.Action) {
		busy, selected = true, id
		delete(messages, id)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			p, err := backend.preview(ctx, id, action, path)
			done <- outcome{plan: p, err: err}
			inv.Invalidate()
		}()
	}
	draw := func(c ui.C, id string, origins []cliOrigin, blocked bool) {
		select {
		case r := <-done:
			busy = false
			if !r.applying && r.err == nil {
				confirm = &r.plan
			} else {
				messages[selected] = r
				if r.applying {
					changed(selected)
				}
			}
		default:
		}
		if r, ok := messages[id]; ok {
			if r.err != nil {
				ui.Wrap(c, r.err.Error()).Color(c.Theme().Danger)
			} else {
				ui.Wrap(c, "npm "+string(r.plan.action)+"完成，已核对全局目录。").Color(c.Theme().Success)
			}
		}
		if busy && selected == id {
			ui.Progress(c, 0).FillWidth().Indeterminate()
			ui.Wrap(c, "正在处理 npm；执行期间不能从此页取消。").Muted()
			return
		}
		if confirm != nil && selected == id {
			p := *confirm
			desc := p.current
			if p.target != "" {
				if desc != "" {
					desc += " → "
				}
				desc += p.target
			}
			ui.Wrap(c, fmt.Sprintf("npm %s %s %s\n全局目录：%s\n只操作此 npm 包，不卸载独立二进制。", p.action, p.pkg, desc, p.runtime.prefix))
			ui.Flow(c.Key("npm-confirm-buttons")).Gap(6).Children(func() {
				button := ui.Button(c.Key("npm-confirm"), "确认 npm "+string(p.action)).Small()
				if p.action == standalone.Uninstall {
					button.DestructiveOutline()
				}
				if button.Clicked() {
					busy, confirm = true, nil
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
						defer cancel()
						done <- outcome{plan: p, applying: true, err: backend.apply(ctx, p)}
						inv.Invalidate()
					}()
				}
				if ui.Button(c.Key("npm-cancel"), "取消 npm 操作").Small().Outline().Clicked() {
					confirm = nil
				}
			})
			return
		}
		disabled := blocked || busy || confirm != nil
		found := false
		for i, origin := range origins {
			if origin.kind != cliNpm {
				continue
			}
			found = true
			row := c.Key("npm-origin").KeyInt(i)
			ui.Flow(row).Gap(6).Children(func() {
				if ui.Button(row.Key("upgrade"), "升级 npm 副本").Small().Outline().Disabled(disabled).Tooltip(origin.path).Clicked() {
					begin(id, origin.path, standalone.Upgrade)
				}
				if ui.Button(row.Key("uninstall"), "卸载 npm 副本").Small().DestructiveOutline().Disabled(disabled).Tooltip(origin.path).Clicked() {
					begin(id, origin.path, standalone.Uninstall)
				}
			})
		}
		if !found && ui.Button(c.Key("npm-install"), "通过 npm 安装").Small().Outline().Disabled(disabled).Clicked() {
			begin(id, "", standalone.Install)
		}
	}
	return draw, func() bool { return busy || confirm != nil }
}
