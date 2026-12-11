package mcp

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"guixu/internal/engine"
	"guixu/internal/ledger"
)

// fakeProbe 是 statusProbe 的假件：逐家给探活结果与落位判定。
type fakeProbe struct {
	st       map[string]engine.ProcessPresence
	err      map[string]error
	placedOK map[string]bool // 键 = id+"@"+version
}

func (f fakeProbe) Presence(id string) (engine.ProcessPresence, error) {
	if err, bad := f.err[id]; bad {
		return engine.ProcessPresence{}, err
	}
	return f.st[id], nil
}

func (f fakeProbe) Placed(id, version string) bool { return f.placedOK[id+"@"+version] }

func inst(origin string, pid uint32) engine.HostedInstance {
	i := engine.HostedInstance{Origin: origin}
	i.Process.PID = pid
	return i
}

func ledgerOf(entries map[string]*ledger.OwnEntry) *ledger.OwnLedger {
	return &ledger.OwnLedger{Schema: ledger.OwnLedgerSchema, Entries: entries}
}

func TestCollectHosted(t *testing.T) {
	tests := []struct {
		name    string
		entries map[string]*ledger.OwnEntry
		probe   fakeProbe
		filter  string
		want    []hostedApp
	}{
		{
			name:    "空账本没有托管",
			entries: map[string]*ledger.OwnEntry{},
			probe:   fakeProbe{},
			want:    nil,
		},
		{
			name: "无版本条目不算托管",
			entries: map[string]*ledger.OwnEntry{
				"alpha": {ActiveVersion: ""},
			},
			probe: fakeProbe{},
			want:  nil,
		},
		{
			name: "在跑一家：本地/外部/未核实分开计",
			entries: map[string]*ledger.OwnEntry{
				"alpha": {ActiveVersion: "1.2.3", Versions: []string{"1.2.3", "1.2.0"}},
			},
			probe: fakeProbe{
				st: map[string]engine.ProcessPresence{"alpha": {Active: "1.2.3", Instances: []engine.HostedInstance{
					inst("本地", 111), inst("外部", 222), inst("来源未核实", 333),
				}}},
				placedOK: map[string]bool{"alpha@1.2.3": true},
			},
			want: []hostedApp{{
				ID: "alpha", ActiveVersion: "1.2.3", Versions: []string{"1.2.3", "1.2.0"},
				Placed: true, Running: true, PIDs: []uint32{111},
				External: 1, Unverified: 1, Note: "没有登记 spec",
			}},
		},
		{
			name: "没有生效版本仍如实列条目",
			entries: map[string]*ledger.OwnEntry{
				"beta": {ActiveVersion: "", Versions: []string{"0.9"}},
			},
			probe: fakeProbe{st: map[string]engine.ProcessPresence{"beta": {}}},
			want: []hostedApp{{
				ID: "beta", Versions: []string{"0.9"}, Note: "没有登记 spec；没有生效版本",
			}},
		},
		{
			name: "生效版本落位缺失",
			entries: map[string]*ledger.OwnEntry{
				"beta": {ActiveVersion: "0.9", Versions: []string{"0.9"}},
			},
			probe: fakeProbe{st: map[string]engine.ProcessPresence{"beta": {Active: "0.9"}}},
			want: []hostedApp{{
				ID: "beta", ActiveVersion: "0.9", Versions: []string{"0.9"},
				Note: "没有登记 spec；生效版本落位缺失",
			}},
		},
		{
			name: "探活失败不吞账本事实",
			entries: map[string]*ledger.OwnEntry{
				"beta": {ActiveVersion: "0.9", Versions: []string{"0.9"}},
			},
			probe: fakeProbe{
				err:      map[string]error{"beta": errors.New("进程表读不到")},
				placedOK: map[string]bool{"beta@0.9": true},
			},
			want: []hostedApp{{
				ID: "beta", ActiveVersion: "0.9", Versions: []string{"0.9"}, Placed: true,
				Note: "没有登记 spec；探活失败",
			}},
		},
		{
			name: "多条按 id 升序，filter 只留一家",
			entries: map[string]*ledger.OwnEntry{
				"zeta":  {Versions: []string{"1.0"}},
				"alpha": {Versions: []string{"2.0"}},
			},
			probe:  fakeProbe{st: map[string]engine.ProcessPresence{}},
			filter: "zeta",
			want: []hostedApp{{
				ID: "zeta", Versions: []string{"1.0"}, Note: "没有登记 spec；没有生效版本",
			}},
		},
		{
			name: "未知标识不编名字",
			entries: map[string]*ledger.OwnEntry{
				"does-not-exist-x": {ActiveVersion: "1.0", Versions: []string{"1.0"}},
			},
			probe: fakeProbe{st: map[string]engine.ProcessPresence{}},
			want: []hostedApp{{
				ID: "does-not-exist-x", ActiveVersion: "1.0", Versions: []string{"1.0"},
				Note: "没有登记 spec；生效版本落位缺失",
			}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := collectHosted(ledgerOf(tc.entries), tc.probe, tc.filter)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("清单对不上\ngot  = %#v\nwant = %#v", got, tc.want)
			}
		})
	}
}

func TestHostedStatusHandlerEmptyLedger(t *testing.T) {
	// 空数据根 = 合法状态（还没托管过任何一家），必须出空清单而非报错。
	h := hostedStatusHandler(t.TempDir())
	req := mcpCallReq(map[string]any{})
	res, err := h(t.Context(), req)
	if err != nil {
		t.Fatalf("handler 返回错误：%v", err)
	}
	text, err := resultText(res)
	if err != nil {
		t.Fatalf("期望成功结果，得到错误：%s", text)
	}
	var payload struct {
		Count int         `json:"count"`
		Apps  []hostedApp `json:"apps"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		t.Fatalf("结果不是合法 JSON：%v（%s）", err, text)
	}
	if payload.Count != 0 || len(payload.Apps) != 0 {
		t.Errorf("空账本应给空清单，got count=%d apps=%d", payload.Count, len(payload.Apps))
	}
}

func TestHostedStatusHandlerFilterMiss(t *testing.T) {
	h := hostedStatusHandler(t.TempDir())
	res, err := h(t.Context(), mcpCallReq(map[string]any{"id": "no-such-id"}))
	if err != nil {
		t.Fatalf("handler 返回错误：%v", err)
	}
	text := firstText(res)
	if !strings.Contains(text, "no-such-id") {
		t.Errorf("filter 落空要如实说明，got：%s", text)
	}
}
