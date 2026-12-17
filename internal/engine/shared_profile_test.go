package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

func TestMottyLegacyProfileSurvivesUpgradeRollbackAndRemoval(t *testing.T) {
	s, _ := spec.Get("motty")
	root := t.TempDir()
	book := ledger.NewOwnLedger(root)
	old := dataroot.VersionDirIn(root, s.ID, "1.0.0")
	legacy := filepath.Join(old, s.Quirks.SharedProfile)
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, text string) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || string(got) != text {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
	write(filepath.Join(old, s.Process.Exe), "old")
	for _, file := range []string{"config.db", "vault.key", "vault.json", "known_hosts", "ai.db"} {
		write(filepath.Join(legacy, file), file)
	}
	book.RecordInstall(s.ID, "1.0.0", ledger.TakeoverRecord{})
	if err := book.SetActive(s.ID, "1.0.0", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	next := portableZip(t, map[string]string{"motty.exe": "new", "motty-data/README.txt": "marker"})
	h := testHost(t, newRepoUpstream(t, map[string][]fakeRelease{s.Source.Owner + "/" + s.Source.Name: {repoRelease("v2.0.0", "motty-2.0.0-windows-amd64.zip", next, digestOf(next))}}))
	h.OwnRoot = root
	result := UpgradeHosted(h, map[string]string{s.ID: "1.0.0"}, false, nil)
	if len(result) != 1 || result[0].State != UpgradeInstalled {
		t.Fatalf("upgrade: %+v", result)
	}
	shared := dataroot.FeatureDataDirIn(root, s.ID)
	newData := filepath.Join(dataroot.VersionDirIn(root, s.ID, "2.0.0"), s.Quirks.SharedProfile)
	for _, file := range []string{"config.db", "vault.key", "vault.json", "known_hosts", "ai.db"} {
		check(filepath.Join(newData, file), file)
	}
	write(filepath.Join(newData, "config.db"), "new host preferences")
	if err := SelectLocalVersion(root, s.ID, "1.0.0"); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(legacy, "config.db"), "new host preferences")
	r := removal{root, func(string) ([]*procinfo.Process, error) { return nil, nil }}
	for _, version := range []string{"2.0.0", "1.0.0"} {
		if _, err := r.Uninstall(s.ID, version, s.ID+"@"+version); err != nil {
			t.Fatal(err)
		}
		check(filepath.Join(shared, "config.db"), "new host preferences")
		check(filepath.Join(shared, "vault.key"), "vault.key")
	}
	if _, err := h.Install(s, "2.0.0", false); err != nil {
		t.Fatal(err)
	}
	check(filepath.Join(newData, "config.db"), "new host preferences")
	check(filepath.Join(newData, "vault.key"), "vault.key")
}

func TestMottyIndependentProfilesBlockSwitchAndRemoval(t *testing.T) {
	s, _ := spec.Get("motty")
	root := t.TempDir()
	book := ledger.NewOwnLedger(root)
	for _, version := range []string{"1", "2"} {
		dir := dataroot.VersionDirIn(root, s.ID, version)
		data := filepath.Join(dir, s.Quirks.SharedProfile)
		if err := os.MkdirAll(data, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, s.Process.Exe), []byte(version), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(data, "config.db"), []byte(version), 0600); err != nil {
			t.Fatal(err)
		}
		book.RecordInstall(s.ID, version, ledger.TakeoverRecord{})
	}
	if err := book.SetActive(s.ID, "1", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	if err := SelectLocalVersion(root, s.ID, "2"); err == nil || !strings.Contains(err.Error(), "两份") {
		t.Fatalf("switch: %v", err)
	}
	r := removal{root, func(string) ([]*procinfo.Process, error) { return nil, nil }}
	if _, err := r.Uninstall(s.ID, "1", s.ID+"@1"); err == nil || !strings.Contains(err.Error(), "仍有资料") {
		t.Fatalf("removal: %v", err)
	}
	for _, version := range []string{"1", "2"} {
		path := filepath.Join(dataroot.VersionDirIn(root, s.ID, version), s.Quirks.SharedProfile, "config.db")
		if got, err := os.ReadFile(path); err != nil || string(got) != version {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
}
