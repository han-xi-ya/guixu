package main

// Persistent port-rule ledger (旧实现portproxy.go alignment, guixu flavor).
//
// 旧实现persists an expected state and pushes it into system netsh portproxy
// through a single elevated batch. guixu has no elevation channel by design
// (the removal page requires an already-elevated process; nothing here pops
// UAC). So persistence here means: the rules 归墟 itself owns (loopback
// listeners forwarded via guest socat) survive on disk and are re-established
// when 归墟 runs again. System netsh rules stay read-only, exactly as before.
//
// Ledger discipline copies 旧实现's: strict load (a corrupt file is never
// silently overwritten — the user fixes or deletes it), atomic write via a
// temp file + rename in the same directory, one rule per listen port, and a
// master auto-restore switch that defaults to off (persisting intent is not
// the same as re-opening sockets unattended).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"guixu/internal/dataroot"
)

// wslPortLedgerRule is one persisted expectation of a 归墟 loopback listener.
type wslPortLedgerRule struct {
	ID         string `json:"id"`
	Distro     string `json:"distro"`
	Host       uint16 `json:"host"`
	Guest      uint16 `json:"guest"`
	Enabled    bool   `json:"enabled"`
	AddedAt    string `json:"addedAt"`
	LastStatus string `json:"lastStatus,omitempty"`
	LastAt     string `json:"lastAt,omitempty"`
}

func (r wslPortLedgerRule) String() string {
	return wslPortSpec{distro: r.Distro, host: r.Host, guest: r.Guest}.String()
}

type wslPortLedger struct {
	AutoRestore bool                `json:"autoRestore"`
	Rules       []wslPortLedgerRule `json:"rules"`
}

func wslPortRulesPath() string {
	return filepath.Join(dataroot.StateDir(), "wsl-port-rules.json")
}

// wslLedgerSeq guards against Windows' coarse clock tick: two upserts inside
// one UnixNano tick would otherwise mint identical rule/entry ids. Shared by
// the port and USB ledgers (ids carry distinct prefixes).
var wslLedgerSeq atomic.Uint64

// wslPortRulesLoad: absent file is an empty ledger; an empty or corrupt file
// is refused, never treated as empty and clobbered on the next save.
func wslPortRulesLoad(path string) (wslPortLedger, error) {
	var led wslPortLedger
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return led, nil
	}
	if err != nil {
		return led, fmt.Errorf("读取端口规则账本失败: %w", err)
	}
	if len(data) == 0 {
		return led, fmt.Errorf("端口规则账本文件为空（%s），已拒绝覆盖写入——请人工修复或删除该文件", path)
	}
	if err := json.Unmarshal(data, &led); err != nil {
		return led, fmt.Errorf("端口规则账本损坏（%s），已拒绝覆盖写入——请人工修复或删除该文件: %w", path, err)
	}
	return led, nil
}

func wslPortRulesSave(path string, led wslPortLedger) error {
	data, err := json.MarshalIndent(led, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".wsl-port-rules-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// wslPortLedgerUpsert adds (or re-enables) the rule for a live listener.
// One listen port = one rule, same as 旧实现's duplicate guard.
func wslPortLedgerUpsert(led wslPortLedger, p wslPortSpec) (wslPortLedger, wslPortLedgerRule, error) {
	if p.host == 0 || p.guest == 0 || p.host == p.guest || p.distro == "" {
		return led, wslPortLedgerRule{}, errors.New("规则不完整，无法持久化")
	}
	for _, old := range led.Rules {
		if old.Host == p.host {
			return led, old, fmt.Errorf("监听端口 %d 已有持久规则（%s），请先修改或删除它", p.host, old.Distro)
		}
	}
	r := wslPortLedgerRule{
		ID:      fmt.Sprintf("pp-%d-%d", time.Now().UnixNano(), wslLedgerSeq.Add(1)),
		Distro:  p.distro,
		Host:    p.host,
		Guest:   p.guest,
		Enabled: true,
		AddedAt: time.Now().Format("2006-01-02 15:04:05"),
	}
	led.Rules = append(led.Rules, r)
	return led, r, nil
}

func wslPortLedgerRemove(led wslPortLedger, id string) (wslPortLedger, wslPortLedgerRule, error) {
	idx := slices.IndexFunc(led.Rules, func(r wslPortLedgerRule) bool { return r.ID == id })
	if idx < 0 {
		return led, wslPortLedgerRule{}, fmt.Errorf("规则 %s 不存在（可能已被删除）", id)
	}
	removed := led.Rules[idx]
	led.Rules = slices.Delete(led.Rules, idx, idx+1)
	return led, removed, nil
}

func wslPortLedgerSetEnabled(led wslPortLedger, id string, enabled bool) (wslPortLedger, error) {
	idx := slices.IndexFunc(led.Rules, func(r wslPortLedgerRule) bool { return r.ID == id })
	if idx < 0 {
		return led, fmt.Errorf("规则 %s 不存在（可能已被删除）", id)
	}
	led.Rules[idx].Enabled = enabled
	return led, nil
}

// wslPortReplayPlan: enabled persisted rules whose listen port is not held by
// a live session rule. Pure so the plan is testable without sockets.
func wslPortReplayPlan(led wslPortLedger, live []uint16) []wslPortLedgerRule {
	var pending []wslPortLedgerRule
	for _, r := range led.Rules {
		if r.Enabled && !slices.Contains(live, r.Host) {
			pending = append(pending, r)
		}
	}
	return pending
}

type wslPortReplayItem struct {
	id    string
	rule  *wslPortRule
	ok    bool
	err   string
	ports wslPortSpec
}

type wslPortReplayOutcome struct{ items []wslPortReplayItem }

// wslPortReplayRules re-establishes each pending persisted rule through the
// same probe→listen→apply chain the UI uses, so a stale expectation (distro
// gone, socat removed, port squatted) fails honestly into the ledger status
// instead of being folded into success.
func wslPortReplayRules(ctx context.Context, rules []wslPortLedgerRule) wslPortReplayOutcome {
	var o wslPortReplayOutcome
	for _, e := range rules {
		if ctx.Err() != nil {
			break
		}
		spec := wslPortSpec{distro: e.Distro, host: e.Host, guest: e.Guest}
		r, err := wslPortReplayOne(ctx, spec)
		it := wslPortReplayItem{id: e.ID, rule: r, ok: err == nil, ports: spec}
		if err != nil {
			it.err = err.Error()
		}
		o.items = append(o.items, it)
	}
	return o
}

// wslPortReplayOne re-establishes a single persisted rule; wslPortReplayRules
// walks the plan and keeps per-rule outcomes for the ledger write-back.
func wslPortReplayOne(ctx context.Context, p wslPortSpec) (*wslPortRule, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ln, err := wslPortPrepare(ctx, nil, p, wslPortProbe, net.Listen)
	rule, ferr := wslPortFinish(ctx, nil, p, ln, err)
	return rule, ferr
}
