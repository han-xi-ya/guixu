package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

// 本机 HTTP 夹具只提供不可执行的标记字节。进程快照也是输入，不枚举或启动进程。
func TestBCUPortablePlacementAndProcessIdentity(t *testing.T) {
	s, ok := spec.Get("bcu")
	if !ok {
		t.Fatal("BCU 未登记")
	}
	const outer = "BCUninstaller.exe"
	const inner = "win-x64/" + outer
	for _, tc := range []struct {
		asset, tag, entry string
	}{
		{"BCUninstaller_6.2.0_portable.zip", "v6.2", inner},
		{"BCUninstaller_6.0.0_portable-x64.zip", "v6.0", outer},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			files := map[string]string{outer: "outer fixture"}
			if tc.entry == inner {
				files[inner] = "inner fixture"
			}
			zip := portableZip(t, files)
			releases := oneRelease(tc.tag, tc.asset, zip)
			newest := fakeRelease{Tag: "v6.3"}
			for _, name := range []string{"BCUninstaller_6.3.0_portable.7z", "BCUninstaller_6.3.0_setup.exe", "BCUninstaller_6.3.0_net8.0-windows10.0.18362.0.zip", "Localisation_Pack_6.3.0.zip"} {
				newest.Assets = append(newest.Assets, fakeAsset{Name: name, Body: zip, Digest: digestOf(zip)})
			}
			h := testHost(t, newUpstream(t, append(releases, newest)))
			plan, err := h.Install(s, "", false)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Asset != tc.asset || plan.ExeSHA256 != hexOf([]byte(files[tc.entry])) {
				t.Fatalf("资产或程序摘要错误：%+v", plan)
			}
			p := LocalProcess{OwnRoot: h.OwnRoot}
			exe, err := p.exePath(s, plan.Version)
			if err != nil || exe != filepath.Join(plan.To, tc.entry) {
				t.Fatalf("实际启动目标 %q：%v", exe, err)
			}
			if err := SelectLocalVersion(h.OwnRoot, s.ID, plan.Version); err != nil {
				t.Fatal(err)
			}
			book, err := ledger.ReadOwnLedger(h.OwnRoot)
			if err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(t.TempDir(), outer)
			if tc.entry == inner {
				other = filepath.Join(plan.To, outer)
			}
			state := p.classifyInstances(s, book, ProcessPresence{Active: plan.Version}, []*procinfo.Process{{Path: exe}, {Path: other}})
			if !state.Instances[0].Current || state.Instances[1].Origin == "本地" {
				t.Fatalf("程序身份混淆：%+v", state)
			}
			if err := os.WriteFile(exe, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := SelectLocalVersion(h.OwnRoot, s.ID, plan.Version); err == nil {
				t.Fatal("实际启动程序已变仍通过摘要复核")
			}
		})
	}
}

func TestBCURequiresOuterLauncher(t *testing.T) {
	s, ok := spec.Get("bcu")
	if !ok {
		t.Fatal("BCU 未登记")
	}
	zip := portableZip(t, map[string]string{"win-x64/BCUninstaller.exe": "not a complete package"})
	h := testHost(t, newUpstream(t, oneRelease("v6.2", "BCUninstaller_6.2.0_portable.zip", zip)))
	if _, err := h.Install(s, "", false); err == nil {
		t.Fatal("没有根目录启动器的 ZIP 不可作为完整便携包落位")
	}
}
