package main

import (
	"errors"
	"testing"

	"guixu/internal/engine"
)

func TestPresenceSummaryDistinguishesOrigin(t *testing.T) {
	for _, tc := range []struct {
		instances []engine.HostedInstance
		err       error
		want      string
	}{
		{nil, nil, "未运行"},
		{nil, errors.New("denied"), "运行状态读取失败"},
		{[]engine.HostedInstance{{Origin: "外部"}}, nil, "外部实例运行"},
		{[]engine.HostedInstance{{Origin: "来源未核实"}}, nil, "实例来源未核实"},
		{[]engine.HostedInstance{{Origin: "本地"}, {Origin: "本地", Current: true}, {Origin: "外部"}}, nil, "运行中 · 外部实例运行"},
	} {
		if got := presenceSummary(engine.ProcessPresence{Instances: tc.instances}, tc.err); got != tc.want {
			t.Errorf("presenceSummary = %q, want %q", got, tc.want)
		}
	}
}
