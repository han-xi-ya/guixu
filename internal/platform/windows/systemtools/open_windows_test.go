package systemtools

import (
	"path/filepath"
	"testing"

	"guixu/internal/systemtool"
)

func TestSystemToolTargets(t *testing.T) {
	const win = `D:\Windows Root`
	system := filepath.Join(win, "System32")
	for tool := range systemtool.Catalog() {
		id := tool.ID
		exe, args, err := target(id, system, win)
		if err != nil || !filepath.IsAbs(exe) {
			t.Fatalf("%s: %q, %v", id, exe, err)
		}
		if id == "hosts" && (len(args) != 1 || args[0] != filepath.Join(system, "drivers", "etc", "hosts")) {
			t.Fatalf("hosts not resolved against system directory: %q", args)
		}
	}
	for _, id := range []string{"", "cmd.exe", "control /name Microsoft.System", `..\regedit.exe`} {
		if exe, _, err := target(id, system, win); err == nil || exe != "" {
			t.Fatalf("accepted unlisted target %q", id)
		}
	}
}
