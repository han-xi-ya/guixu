package main

// USB auto-share ledger (旧实现usb.go alignment, guixu flavor).
//
// 旧实现persists an expectation ("this device should be attached to WSL")
// in its own ledger and replays it on startup, on distro (re)start and via a
// resident 15s watcher, binding through an elevated batch when needed.
// guixu keeps the ledger + replay shape but stays inside its own boundaries:
//   - no elevation channel exists → replay NEVER binds. Entries whose device
//     is present but not yet shared are skipped with that reason recorded;
//   - attach targets the default WSL 2 environment (usbipd attach --wsl),
//     which serves every distro in the same VM — 旧实现names a distro, same
//     effective reach;
//   - no background watcher: replay fires when the USB page opens (auto
//     switch on), on "立即重放", and after each device refresh.
//
// Attached semantics follow 旧实现's planUsbReplay: already-attached devices
// are skipped (never re-attached or detached), absent devices wait, ambiguous
// identity is refused, and every outcome lands on the entry's lastStatus.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"guixu/internal/dataroot"
)

// step kinds emitted by wslUSBSharePlan (旧实现's attach / skip vocabulary).
const (
	usbShareStepAttach = "attach"
	usbShareStepSkip   = "skip"
)

type wslUSBShareEntry struct {
	ID            string `json:"id"`
	BusID         string `json:"busId"` // topology hint only; a hit still needs identity proof
	InstanceID    string `json:"instanceId,omitempty"`
	PersistedGuid string `json:"persistedGuid,omitempty"`
	Description   string `json:"description,omitempty"`
	Enabled       bool   `json:"enabled"`
	AddedAt       string `json:"addedAt"`
	LastStatus    string `json:"lastStatus,omitempty"`
	LastAt        string `json:"lastAt,omitempty"`
}

type wslUSBShareLedger struct {
	AutoAttach bool               `json:"autoAttach"`
	Entries    []wslUSBShareEntry `json:"entries"`
}

func wslUSBSharePath() string {
	return filepath.Join(dataroot.StateDir(), "wsl-usb-share.json")
}

// wslUSBShareLoad mirrors 旧实现's strict ledger read: absent file is empty,
// empty/corrupt files are refused and never silently overwritten.
func wslUSBShareLoad(path string) (wslUSBShareLedger, error) {
	var led wslUSBShareLedger
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return led, nil
	}
	if err != nil {
		return led, fmt.Errorf("读取 USB 共享账本失败: %w", err)
	}
	if len(data) == 0 {
		return led, fmt.Errorf("USB 共享账本文件为空（%s），已拒绝覆盖写入——请人工修复或删除该文件", path)
	}
	if err := json.Unmarshal(data, &led); err != nil {
		return led, fmt.Errorf("USB 共享账本损坏（%s），已拒绝覆盖写入——请人工修复或删除该文件: %w", path, err)
	}
	return led, nil
}

func wslUSBShareSave(path string, led wslUSBShareLedger) error {
	data, err := json.MarshalIndent(led, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".wsl-usb-share-*")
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

// usbConnectedDevice mirrors 旧实现's Connected(): a bus id that fits the
// shape means the device is on the tree right now.
func usbConnectedDevice(d wslUSBDevice) bool {
	return d.BusID != "" && usbBus.MatchString(d.BusID)
}

// usbStableIdentity: guixu has no VID/PID snapshot, so an entry must carry
// InstanceID and/or PersistedGuid — 旧实现's most conservative档 (no bare
// BusID operations).
func usbShareHasIdentity(e wslUSBShareEntry) bool {
	return e.InstanceID != "" || e.PersistedGuid != ""
}

func usbShareIdentityMatches(e wslUSBShareEntry, d wslUSBDevice) bool {
	if e.InstanceID != "" && d.InstanceID != "" && strings.EqualFold(e.InstanceID, d.InstanceID) {
		return true
	}
	return e.PersistedGuid != "" && d.PersistedGuid != "" && strings.EqualFold(e.PersistedGuid, d.PersistedGuid)
}

// wslUSBShareRegister adds or updates the entry for a present device.
// Re-registering the same bus id keeps the entry identity (旧实现's rule).
func wslUSBShareRegister(led wslUSBShareLedger, d wslUSBDevice) (wslUSBShareLedger, wslUSBShareEntry, bool, error) {
	if !usbConnectedDevice(d) {
		return led, wslUSBShareEntry{}, false, fmt.Errorf("设备 %s 此刻不在场（或总线号已变化），请把设备插上再来登记", d.BusID)
	}
	if d.InstanceID == "" && d.PersistedGuid == "" {
		return led, wslUSBShareEntry{}, false, errors.New("设备缺少可核验的稳定身份（InstanceID/GUID），不登记自动共享")
	}
	entry := wslUSBShareEntry{
		ID:            fmt.Sprintf("usb-%d-%d", time.Now().UnixNano(), wslLedgerSeq.Add(1)),
		BusID:         d.BusID,
		InstanceID:    d.InstanceID,
		PersistedGuid: d.PersistedGuid,
		Description:   d.Description,
		Enabled:       true,
		AddedAt:       time.Now().Format("2006-01-02 15:04:05"),
	}
	existed := false
	if idx := slices.IndexFunc(led.Entries, func(e wslUSBShareEntry) bool { return strings.EqualFold(e.BusID, entry.BusID) }); idx >= 0 {
		entry.ID = led.Entries[idx].ID // rebinding keeps the ledger identity
		led.Entries[idx] = entry
		existed = true
	} else {
		led.Entries = append(led.Entries, entry)
	}
	return led, entry, existed, nil
}

func wslUSBShareSetEnabled(led wslUSBShareLedger, id string, enabled bool) (wslUSBShareLedger, error) {
	idx := slices.IndexFunc(led.Entries, func(e wslUSBShareEntry) bool { return e.ID == id })
	if idx < 0 {
		return led, fmt.Errorf("账本条目 %s 不存在（可能已被删除）", id)
	}
	led.Entries[idx].Enabled = enabled
	return led, nil
}

func wslUSBShareRemove(led wslUSBShareLedger, id string) (wslUSBShareLedger, wslUSBShareEntry, error) {
	idx := slices.IndexFunc(led.Entries, func(e wslUSBShareEntry) bool { return e.ID == id })
	if idx < 0 {
		return led, wslUSBShareEntry{}, fmt.Errorf("账本条目 %s 不存在（可能已被删除）", id)
	}
	removed := led.Entries[idx]
	led.Entries = slices.Delete(led.Entries, idx, idx+1)
	return led, removed, nil
}

type wslUSBShareStep struct {
	Kind   string // usbShareStepAttach | usbShareStepSkip
	Entry  wslUSBShareEntry
	Device wslUSBDevice
	Reason string
}

// wslUSBShareMatch resolves one entry against the live table (旧实现's
// matchUsbDevice): original bus id hits still need identity proof; a moved
// port is accepted only on a unique stable identity; ambiguity refuses.
func wslUSBShareMatch(e wslUSBShareEntry, devices []wslUSBDevice) (wslUSBDevice, string, bool) {
	var busHit, busSeen = -1, -1
	var connected []int
	for i, d := range devices {
		if !usbConnectedDevice(d) {
			continue
		}
		connected = append(connected, i)
		if strings.EqualFold(d.BusID, e.BusID) {
			if usbShareHasIdentity(e) && usbShareIdentityMatches(e, d) {
				busHit = i
			} else if busSeen < 0 {
				busSeen = i
			}
		}
	}
	if busHit >= 0 {
		return devices[busHit], "", true
	}
	if busSeen >= 0 {
		return wslUSBDevice{}, "同端口当前是其他设备（或账本无可核验身份），已跳过", false
	}
	var hits []wslUSBDevice
	for _, i := range connected {
		if usbShareHasIdentity(e) && usbShareIdentityMatches(e, devices[i]) {
			hits = append(hits, devices[i])
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], fmt.Sprintf("（换插口，现总线号 %s）", hits[0].BusID), true
	case 0:
		return wslUSBDevice{}, "", false
	default:
		return wslUSBDevice{}, "检测到多个相同身份候选，无法安全确认物理设备，已跳过", false
	}
}

// wslUSBSharePlan turns ledger × device table into an action sequence (pure,
// offline-testable). Already-attached entries are skipped, never re-attached;
// unbound devices are skipped because binding would need elevation.
func wslUSBSharePlan(entries []wslUSBShareEntry, devices []wslUSBDevice) []wslUSBShareStep {
	var steps []wslUSBShareStep
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		dev, note, found := wslUSBShareMatch(e, devices)
		if !found {
			reason := note
			if reason == "" {
				reason = "设备不在场（等待重新插入后自动补挂）"
			}
			steps = append(steps, wslUSBShareStep{Kind: usbShareStepSkip, Entry: e, Reason: reason})
			continue
		}
		switch dev.stateName() {
		case "不兼容":
			steps = append(steps, wslUSBShareStep{Kind: usbShareStepSkip, Entry: e, Device: dev, Reason: "不兼容的集线器，usbipd 拒绝共享"})
		case "已附加":
			steps = append(steps, wslUSBShareStep{Kind: usbShareStepSkip, Entry: e, Device: dev, Reason: "已附加" + note})
		case "已绑定":
			if dev.args("附加") == nil {
				steps = append(steps, wslUSBShareStep{Kind: usbShareStepSkip, Entry: e, Device: dev, Reason: "设备参数不可信（总线号/实例身份格式异常），已跳过"})
				continue
			}
			steps = append(steps, wslUSBShareStep{Kind: usbShareStepAttach, Entry: e, Device: dev, Reason: note})
		default:
			steps = append(steps, wslUSBShareStep{Kind: usbShareStepSkip, Entry: e, Device: dev, Reason: "未绑定：绑定需要管理员权限，归墟不自动绑定，请先手动「绑定」" + note})
		}
	}
	return steps
}

type wslUSBShareOutcome struct {
	Updated wslUSBShareLedger
	Summary string
}

// wslUSBShareReplay runs one replay round: read table → plan → attach. Every
// step lands on the entry's lastStatus; failures never abort the round and
// never fake success.
func wslUSBShareReplay(ctx context.Context, led wslUSBShareLedger, read func() ([]wslUSBDevice, error), attach func(wslUSBDevice) error) wslUSBShareOutcome {
	now := time.Now().Format("2006-01-02 15:04:05")
	devices, err := read()
	if err != nil {
		return wslUSBShareOutcome{Updated: led, Summary: "重放未执行：读取设备表失败（" + err.Error() + "）"}
	}
	var attached, skipped, failed int
	var notes []string
	steps := wslUSBSharePlan(led.Entries, devices)
	for _, st := range steps {
		if ctx.Err() != nil {
			break
		}
		idx := slices.IndexFunc(led.Entries, func(e wslUSBShareEntry) bool { return e.ID == st.Entry.ID })
		if idx < 0 {
			continue
		}
		switch st.Kind {
		case usbShareStepSkip:
			skipped++
			led.Entries[idx].LastStatus = "跳过：" + st.Reason
			led.Entries[idx].LastAt = now
			notes = append(notes, fmt.Sprintf("%s：%s", st.Entry.Description, st.Reason))
		case usbShareStepAttach:
			if err := attach(st.Device); err != nil {
				failed++
				led.Entries[idx].LastStatus = "附加失败：" + err.Error()
			} else {
				attached++
				led.Entries[idx].LastStatus = "已附加" + st.Reason
			}
			led.Entries[idx].LastAt = now
		}
	}
	summary := fmt.Sprintf("重放完成：附加 %d，跳过 %d，失败 %d", attached, skipped, failed)
	if len(notes) > 0 {
		summary += "（" + strings.Join(notes, "；") + "）"
	}
	return wslUSBShareOutcome{Updated: led, Summary: summary}
}
