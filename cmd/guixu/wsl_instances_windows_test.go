package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstanceDestinationsPreserveExistingData(t *testing.T) {
	root := t.TempDir()
	loc := map[string]string{"Ubuntu": filepath.Join(root, "Ubuntu")}
	p := instancePlan{op: "克隆", name: "Ubuntu", base: loc["Ubuntu"], newName: "Copy", dir: filepath.Join(root, "Copy"), file: filepath.Join(root, "backup.tar")}
	if err := p.check(loc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.file, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.check(loc); err == nil {
		t.Fatal("accepted existing backup")
	}
	p.file = filepath.Join(root, "other.tar")
	p.dir = filepath.Join(loc["Ubuntu"], "nested")
	if err := p.check(loc); err == nil {
		t.Fatal("accepted destination inside source")
	}
	p.dir = filepath.Join(root, "Copy")
	p.newName = "ubuntu"
	if err := p.check(loc); err == nil {
		t.Fatal("accepted existing registration with different case")
	}
}

func TestInstancePathsAndSelection(t *testing.T) {
	for _, path := range []string{`relative\backup.tar`, `C:\WSL\..\backup.tar`, `\\server\share\backup.tar`, `C:\WSL\backup.tar:stream`, `C:\WSL\NUL.tar`} {
		if _, err := instancePath(path); err == nil {
			t.Errorf("accepted %q", path)
		}
	}
	if instanceInside(`C:\WSL2\new`, `C:\WSL`) || !instanceInside(`c:\wsl\new`, `\\?\C:\WSL`) {
		t.Fatal("instance directory boundary mismatch")
	}
	p := instancePlan{op: "注销", name: "Ubuntu", base: `D:\old`}
	if err := p.check(map[string]string{"Ubuntu": `D:\new`}); err == nil {
		t.Fatal("accepted replaced instance")
	}
}

func TestInstanceDraftDoesNotCarryIntentAcrossContexts(t *testing.T) {
	old := instancePlan{name: "Ubuntu", base: `D:\Ubuntu`, op: "克隆", newName: "Copy", dir: `D:\Copy`, file: `D:\copy.tar`}
	for _, tc := range []struct {
		name   string
		change func(*instancePlan)
		want   instancePlan
	}{
		{"switch instance", func(p *instancePlan) { p.selectInstance("Debian", `D:\Debian`) }, instancePlan{name: "Debian", base: `D:\Debian`}},
		{"refresh", func(p *instancePlan) { p.selectInstance("", "") }, instancePlan{}},
		{"switch group", func(p *instancePlan) { p.selectOperation("") }, instancePlan{name: old.name, base: old.base}},
		{"switch operation", func(p *instancePlan) { p.selectOperation("注销") }, instancePlan{name: old.name, base: old.base, op: "注销"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := old
			tc.change(&p)
			if p != tc.want {
				t.Fatalf("draft after context change = %+v; want %+v", p, tc.want)
			}
		})
	}
}
