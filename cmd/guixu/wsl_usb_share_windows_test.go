package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUSBShareLedgerStrict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wsl-usb-share.json")

	if led, err := wslUSBShareLoad(path); err != nil || led.AutoAttach || len(led.Entries) != 0 {
		t.Fatalf("absent file: %+v, %v", led, err)
	}
	dev := wslUSBDevice{BusID: "1-3", InstanceID: "USB\\VID_046D&PID_C085\\5&1", Description: "Mouse"}
	led, entry, existed, err := wslUSBShareRegister(wslUSBShareLedger{}, dev)
	if err != nil || existed {
		t.Fatalf("register: %v, %v", led, err)
	}
	if entry.ID == "" || !entry.Enabled || entry.AddedAt == "" {
		t.Fatalf("entry fields: %+v", entry)
	}
	if err := wslUSBShareSave(path, led); err != nil {
		t.Fatal(err)
	}
	got, err := wslUSBShareLoad(path)
	if err != nil || len(got.Entries) != 1 || got.Entries[0] != entry {
		t.Fatalf("round trip: %+v, %v", got, err)
	}

	if err := os.WriteFile(path, []byte("   "), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wslUSBShareLoad(path); err == nil || !strings.Contains(err.Error(), "拒绝覆盖写入") {
		t.Fatalf("empty file must refuse: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"entries": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wslUSBShareLoad(path); err == nil || !strings.Contains(err.Error(), "损坏") {
		t.Fatalf("corrupt file must refuse: %v", err)
	}
}

func TestUSBShareRegisterGuards(t *testing.T) {
	// Absent device (no bus id) — 旧实现refuses to register what it cannot match.
	if _, _, _, err := wslUSBShareRegister(wslUSBShareLedger{}, wslUSBDevice{PersistedGuid: "8aff0eec-c0b5-4d24-b4d6-a1c5c4f1b7e6"}); err == nil {
		t.Fatal("offline device must not be registered")
	}
	// Present but no stable identity: BusID alone is not proof.
	if _, _, _, err := wslUSBShareRegister(wslUSBShareLedger{}, wslUSBDevice{BusID: "2-1"}); err == nil {
		t.Fatal("identity-less device must not be registered")
	}
	// Re-registering the same bus id keeps the ledger identity (旧实现's rule).
	dev := wslUSBDevice{BusID: "1-3", InstanceID: "USB\\X\\1", Description: "old name"}
	led, first, existed, err := wslUSBShareRegister(wslUSBShareLedger{}, dev)
	if err != nil || existed {
		t.Fatal(err, existed)
	}
	dev.Description = "new name"
	led, second, existed, err := wslUSBShareRegister(led, dev)
	if err != nil || !existed || second.ID != first.ID || len(led.Entries) != 1 || second.Description != "new name" {
		t.Fatalf("re-register: %+v vs %+v, existed=%v, err=%v", first, second, existed, err)
	}
}

func TestUSBSharePlanAttachedSemantics(t *testing.T) {
	entry := func(id, bus, inst string) wslUSBShareEntry {
		return wslUSBShareEntry{ID: id, BusID: bus, InstanceID: inst, Enabled: true}
	}
	shared := wslUSBDevice{BusID: "1-3", InstanceID: "I1", Description: "key", State: "Shared"}
	attached := wslUSBDevice{BusID: "1-4", InstanceID: "I2", Description: "stick", State: "Attached"}
	notShared := wslUSBDevice{BusID: "1-5", InstanceID: "I3", Description: "idle", State: "Not shared"}
	incompatible := wslUSBDevice{BusID: "1-6", InstanceID: "I4", Description: "hub", State: "Incompatible hub"}
	otherOnBus := wslUSBDevice{BusID: "1-3", InstanceID: "OTHER", Description: "squatter", State: "Shared"}
	twinA := wslUSBDevice{BusID: "2-1", InstanceID: "T", Description: "twinA", State: "Shared"}
	twinB := wslUSBDevice{BusID: "2-2", InstanceID: "T", Description: "twinB", State: "Shared"}

	devices := []wslUSBDevice{shared, attached, notShared, incompatible, otherOnBus, twinA, twinB}
	cases := []struct {
		name       string
		entries    []wslUSBShareEntry
		wantKind   string
		wantReason string
	}{
		{"attach shared", []wslUSBShareEntry{entry("a", "1-3", "I1")}, usbShareStepAttach, ""},
		{"attached skips", []wslUSBShareEntry{entry("b", "1-4", "I2")}, usbShareStepSkip, "已附加"},
		{"incompatible skips", []wslUSBShareEntry{entry("c", "1-6", "I4")}, usbShareStepSkip, "不兼容"},
		{"not shared needs manual bind", []wslUSBShareEntry{entry("d", "1-5", "I3")}, usbShareStepSkip, "管理员"},
		{"bus squatted by other device", []wslUSBShareEntry{entry("e", "1-3", "ZZZ")}, usbShareStepSkip, "其他设备"},
		{"ambiguous twins refuse", []wslUSBShareEntry{entry("f", "9-9", "T")}, usbShareStepSkip, "多个"},
		{"absent waits", []wslUSBShareEntry{entry("g", "9-9", "GONE")}, usbShareStepSkip, "不在场"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			steps := wslUSBSharePlan(tc.entries, devices)
			if len(steps) != 1 || steps[0].Kind != tc.wantKind || !strings.Contains(steps[0].Reason, tc.wantReason) {
				t.Fatalf("steps = %+v", steps)
			}
		})
	}
	// Moved port, unique identity: attach with the new bus id noted.
	steps := wslUSBSharePlan([]wslUSBShareEntry{{ID: "h", BusID: "0-0", InstanceID: "I1", Enabled: true}}, devices)
	if len(steps) != 1 || steps[0].Kind != usbShareStepAttach || !strings.Contains(steps[0].Reason, "换插口") || steps[0].Device.BusID != "1-3" {
		t.Fatalf("moved-port plan: %+v", steps)
	}
	// Disabled entries never plan.
	if steps := wslUSBSharePlan([]wslUSBShareEntry{{ID: "i", BusID: "1-3", InstanceID: "I1"}}, devices); len(steps) != 0 {
		t.Fatalf("disabled entry planned: %+v", steps)
	}
}

func TestUSBShareReplayRecordsEveryOutcome(t *testing.T) {
	devices := []wslUSBDevice{
		{BusID: "1-3", InstanceID: "I1", Description: "key", State: "Shared"},
		{BusID: "1-4", InstanceID: "I2", Description: "stick", State: "Shared"},
	}
	led := wslUSBShareLedger{Entries: []wslUSBShareEntry{
		{ID: "ok", BusID: "1-3", InstanceID: "I1", Enabled: true, Description: "key"},
		{ID: "bad", BusID: "1-4", InstanceID: "I2", Enabled: true, Description: "stick"},
		{ID: "gone", BusID: "9-9", InstanceID: "I9", Enabled: true, Description: "absent"},
	}}
	var attachedBuses []string
	o := wslUSBShareReplay(context.Background(), led,
		func() ([]wslUSBDevice, error) { return devices, nil },
		func(d wslUSBDevice) error {
			if d.BusID == "1-4" {
				return errors.New("设备拒绝附加")
			}
			attachedBuses = append(attachedBuses, d.BusID)
			return nil
		})
	if len(attachedBuses) != 1 || attachedBuses[0] != "1-3" {
		t.Fatalf("attach calls: %v", attachedBuses)
	}
	byID := map[string]wslUSBShareEntry{}
	for _, e := range o.Updated.Entries {
		byID[e.ID] = e
	}
	if !strings.HasPrefix(byID["ok"].LastStatus, "已附加") || byID["ok"].LastAt == "" {
		t.Errorf("ok entry: %+v", byID["ok"])
	}
	if !strings.Contains(byID["bad"].LastStatus, "附加失败") || !strings.Contains(byID["bad"].LastStatus, "设备拒绝附加") {
		t.Errorf("failed entry must keep the real error: %+v", byID["bad"])
	}
	if !strings.Contains(byID["gone"].LastStatus, "不在场") {
		t.Errorf("absent entry: %+v", byID["gone"])
	}
	if !strings.Contains(o.Summary, "附加 1，跳过 1，失败 1") {
		t.Errorf("summary: %q", o.Summary)
	}

	// Device table unreadable: nothing runs, the failure is stated verbatim.
	o = wslUSBShareReplay(context.Background(), led,
		func() ([]wslUSBDevice, error) { return nil, errUSBNotInstalled },
		func(wslUSBDevice) error { t.Fatal("attach must not run"); return nil })
	if !strings.Contains(o.Summary, "重放未执行") {
		t.Errorf("unreadable table: %q", o.Summary)
	}
}
