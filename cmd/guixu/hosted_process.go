package main

import (
	"fmt"

	"github.com/vivaui/viva/app"
	"guixu/internal/engine"
	"guixu/internal/spec"
	"guixu/internal/ui"
)

func wireHostedProcess(m *ui.Model, inv *app.Invalidator, askKill func(id string) bool) {
	p := engine.LocalProcess{}
	m.SetProcessLoader(func(id string, deliver func(ui.ProcessView, error)) {
		go func() {
			state, err := p.Presence(id)
			v := ui.ProcessView{Active: state.Active, StartBlocked: state.StartBlocked}
			s, _ := spec.Get(id)
			v.Headless = s.Process.Headless
			// AskBeforeKill 接线：装配层注入的偏好回读按家判定；nil = 未接线 → 照问（安全默认）。
			v.AskKill = func() bool { return askKill == nil || askKill(id) }
			run := func(target *engine.HostedInstance, force bool, done func(error)) {
				go func() { err := p.ControlCurrent(id, state.Active, target, force); inv.Post(func() { done(err) }) }()
			}
			if err == nil && state.StartBlocked == "" && !v.Headless {
				v.Start = func(done func(error)) { run(nil, false, done) }
			}
			for _, instance := range state.Instances {
				i := instance
				row := ui.ProcessRow{Label: fmt.Sprintf("%s · %s · PID %d", i.Origin, i.Version, i.Process.PID)}
				if i.Process.DetailErr != nil {
					row.Label += " · " + i.Process.DetailErr.Error()
				}
				if i.Current {
					row.Stop = func(force bool, done func(error)) { run(&i, force, done) }
				}
				if i.Current && s.Process.ResetHotkey != 0 {
					row.Reset = func(done func(error)) {
						go func() { err := p.ResetCurrent(id, state.Active, i); inv.Post(func() { done(err) }) }()
					}
				}
				v.Rows = append(v.Rows, row)
			}
			inv.Post(func() { deliver(v, err) })
		}()
	})
}
