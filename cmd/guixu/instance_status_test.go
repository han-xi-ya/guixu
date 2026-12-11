package main

import (
	"testing"
	"time"

	"guixu/internal/engine"
	"guixu/internal/platform/windows/procinfo"
)

func TestInstanceStatusesUseEachProcessStart(t *testing.T) {
	now := time.Unix(30000, 0)
	state := engine.ProcessPresence{Instances: []engine.HostedInstance{
		{Process: procinfo.Process{PID: 31, StartedAt: now.Add(-2 * time.Hour)}},
		{Process: procinfo.Process{PID: 42}},
	}}
	got := instanceStatuses(state, now)
	if got[0].PID != 31 || got[0].Uptime != "2 小时" || got[1].PID != 42 || got[1].Uptime != "" {
		t.Fatal(got)
	}
	if next := instanceStatuses(state, now.Add(time.Minute)); next[0].Uptime != "2 小时 1 分" {
		t.Fatal(next)
	}
}
