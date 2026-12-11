package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
)

func TestHostedPresenceBindsOnlyRegisteredActiveImage(t *testing.T) {
	root := t.TempDir()
	p := LocalProcess{OwnRoot: root}
	s, err := specOf("airsnip")
	if err != nil {
		t.Fatal(err)
	}
	book := ledger.NewOwnLedger(root)
	book.Entries[s.ID] = &ledger.OwnEntry{ActiveVersion: "2.0", Versions: []string{"1.0", "2.0"}}
	var processes []*procinfo.Process
	for _, v := range book.Entries[s.ID].Versions {
		dir := filepath.Join(dataroot.VersionDirIn(root, s.ID, v), "portable")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, s.Process.Exe)
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		processes = append(processes, &procinfo.Process{Path: path})
	}
	processes = append(processes, &procinfo.Process{Path: filepath.Join(root, "external", "airsnip_2.0", s.Process.Exe)}, &procinfo.Process{DetailErr: errors.New("拒绝访问")})
	st := p.classifyInstances(s, book, ProcessPresence{Active: "2.0"}, processes)
	for i, expected := range []struct {
		origin, version string
		current         bool
	}{
		{"本地", "1.0", false}, {"本地", "2.0", true}, {"外部", "2.0（目录标识）", false}, {"来源未核实", "未知", false},
	} {
		got := st.Instances[i]
		if got.Origin != expected.origin || got.Version != expected.version || got.Current != expected.current {
			t.Errorf("实例 %d = %+v", i, got)
		}
	}
}
