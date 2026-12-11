package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWslPortRulesLoadStrict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wsl-port-rules.json")

	// Absent file is an empty ledger, not an error.
	led, err := wslPortRulesLoad(path)
	if err != nil || led.AutoRestore || len(led.Rules) != 0 {
		t.Fatalf("absent file: %+v, %v", led, err)
	}

	// Round trip keeps every field.
	led.AutoRestore = true
	led, rule, err := wslPortLedgerUpsert(led, wslPortSpec{distro: "Debian", host: 18080, guest: 8080})
	if err != nil {
		t.Fatal(err)
	}
	if err := wslPortRulesSave(path, led); err != nil {
		t.Fatal(err)
	}
	got, err := wslPortRulesLoad(path)
	if err != nil || got.AutoRestore != true || len(got.Rules) != 1 || got.Rules[0] != rule {
		t.Fatalf("round trip: %+v, %v", got, err)
	}

	// Empty and corrupt files refuse to load — and must never be silently
	// overwritten by a save path (the refusal is the whole point).
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wslPortRulesLoad(path); err == nil || !strings.Contains(err.Error(), "拒绝覆盖写入") {
		t.Fatalf("empty file must refuse: %v", err)
	}
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := wslPortRulesLoad(path); err == nil || !strings.Contains(err.Error(), "损坏") {
		t.Fatalf("corrupt file must refuse: %v", err)
	}

	// Save leaves exactly one file behind (temp+rename, no leftovers).
	os.RemoveAll(dir)
	os.MkdirAll(dir, 0o700)
	if err := wslPortRulesSave(path, led); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "wsl-port-rules.json" {
		t.Fatalf("save leftovers: %v, %v", entries, err)
	}
}

func TestWslPortLedgerUpsertGuards(t *testing.T) {
	var led wslPortLedger
	led, _, err := wslPortLedgerUpsert(led, wslPortSpec{distro: "Debian", host: 18080, guest: 8080})
	if err != nil {
		t.Fatal(err)
	}
	// One listen port = one rule (旧实现's duplicate guard).
	if _, _, err := wslPortLedgerUpsert(led, wslPortSpec{distro: "Ubuntu", host: 18080, guest: 9090}); err == nil {
		t.Fatal("duplicate listen port must be refused")
	}
	for _, bad := range []wslPortSpec{
		{distro: "Debian", host: 0, guest: 1},
		{distro: "Debian", host: 1, guest: 0},
		{distro: "Debian", host: 5, guest: 5},
		{distro: "", host: 1, guest: 2},
	} {
		if _, _, err := wslPortLedgerUpsert(wslPortLedger{}, bad); err == nil {
			t.Errorf("incomplete spec %v accepted", bad)
		}
	}
	// Removal by id, twice: second one honestly fails.
	led, removed, err := wslPortLedgerRemove(led, led.Rules[0].ID)
	if err != nil || removed.Host != 18080 || len(led.Rules) != 0 {
		t.Fatalf("remove: %+v, %v", led, err)
	}
	if _, _, err := wslPortLedgerRemove(led, removed.ID); err == nil {
		t.Fatal("removing a missing rule must fail")
	}
}

func TestWslPortReplayPlan(t *testing.T) {
	var led wslPortLedger
	led, _, err := wslPortLedgerUpsert(led, wslPortSpec{distro: "Debian", host: 18080, guest: 8080})
	if err != nil {
		t.Fatal(err)
	}
	led, r2, err := wslPortLedgerUpsert(led, wslPortSpec{distro: "Ubuntu", host: 19090, guest: 9090})
	if err != nil {
		t.Fatal(err)
	}
	led, r3, err := wslPortLedgerUpsert(led, wslPortSpec{distro: "Debian", host: 20020, guest: 7070})
	if err != nil {
		t.Fatal(err)
	}
	led, err = wslPortLedgerSetEnabled(led, r3.ID, false)
	if err != nil {
		t.Fatal(err)
	}

	// r1 live → skipped; r2 pending; r3 disabled → pending even though live would matter not.
	plan := wslPortReplayPlan(led, []uint16{18080})
	if len(plan) != 1 || plan[0].ID != r2.ID {
		t.Fatalf("plan = %+v", plan)
	}
	if len(wslPortReplayPlan(led, nil)) != 2 {
		t.Fatal("empty live table must plan both enabled rules")
	}
	// Unknown ids fail closed on enable/disable.
	if _, err := wslPortLedgerSetEnabled(led, "nope", true); err == nil {
		t.Fatal("unknown rule id must fail")
	}
}

func TestWslPortRulesPathHonorsDataRoot(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	t.Setenv("GUIXU_DATA_ROOT", filepath.Join(root, "guixu"))
	if got := wslPortRulesPath(); !strings.HasPrefix(got, filepath.Join(root, "guixu", "state")) {
		t.Fatalf("ledger must live under the guixu state dir, got %q", got)
	}
}
