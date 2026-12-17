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

func TestPaperTodoPortableData(t *testing.T) {
	const tag = "v3.40"
	const version = "3.40"
	const prefix = "PaperTodo-" + tag
	payload := []byte("MZ self-contained fixture")
	slim := []byte("MZ slim fixture")
	s, ok := spec.Get("papertodo")
	if !ok {
		t.Fatal("missing PaperTodo spec")
	}
	h := testHost(t, newUpstream(t, []fakeRelease{{Tag: tag, Assets: []fakeAsset{
		{Name: prefix + "-win-x64-no-runtime.exe", Body: slim, Digest: digestOf(slim)},
		{Name: prefix + "-win7BestEffort-win-x64-self-contained.exe", Body: []byte("legacy"), Digest: digestOf([]byte("legacy"))},
		{Name: prefix + "-win-x64-self-contained.exe", Body: payload, Digest: digestOf(payload)},
	}}}))
	h.Variant = spec.PackageStandalone
	target := dataroot.VersionDirIn(h.OwnRoot, s.ID, version)
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(target, "data.json")
	writeNote := func() {
		t.Helper()
		if err := os.WriteFile(data, []byte(`{"note":"keep"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	assertNote := func() {
		t.Helper()
		if got, err := os.ReadFile(data); err != nil || string(got) != `{"note":"keep"}` {
			t.Fatalf("note lost or changed: %q, %v", got, err)
		}
	}
	writeNote()
	if _, err := h.Install(s, tag, false); err == nil || !strings.Contains(err.Error(), "未登记的落位") {
		t.Fatalf("unregistered data should block install: %v", err)
	}
	assertNote()
	backup := filepath.Join(h.OwnRoot, "paper-backup")
	if err := os.Rename(target, backup); err != nil {
		t.Fatal(err)
	}
	plan, err := h.Install(s, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "PaperTodo.exe")); err != nil || string(got) != string(payload) || plan.ExeSHA256 != hexOf(payload) {
		t.Fatalf("wrong payload: %q, %v, plan %+v", got, err, plan)
	}
	writeNote()
	r := removal{h.OwnRoot, func(string) ([]*procinfo.Process, error) { return nil, nil }}
	for _, confirm := range []string{"", s.ID + "@" + version} {
		if _, err := r.Uninstall(s.ID, version, confirm); err == nil || !strings.Contains(err.Error(), data) {
			t.Fatalf("uninstall with %q should identify the protected data: %v", confirm, err)
		}
		assertNote()
	}
	fixtureRuntime(t)
	h.Variant, h.SwitchVariant = spec.PackageSlim, true
	if _, err := h.Install(s, version, false); err != nil {
		t.Fatal(err)
	}
	assertNote()
	got, err := os.ReadFile(filepath.Join(target, s.Layout.Anchor))
	if err != nil || string(got) != string(slim) {
		t.Fatalf("wrong switched binary: %q, %v", got, err)
	}
	rows, err := h.ListRemote(s)
	if err != nil || len(rows.Rows) != 1 || rows.Rows[0].InstalledPackage != "精简版" || len(rows.Rows[0].Packages) != 1 || rows.Rows[0].Packages[0].Variant != spec.PackageStandalone {
		t.Fatalf("should offer switching back to standalone: %+v, %v", rows, err)
	}
	book, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil || book.Entries[s.ID].ActiveVersion != version || book.Entries[s.ID].Takeovers[version].ExeSHA256 != hexOf(slim) {
		t.Fatalf("active version lost after refused uninstall: %v", err)
	}
	if err := os.Rename(data, filepath.Join(backup, "installed-data.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Uninstall(s.ID, version, s.ID+"@"+version); err != nil {
		t.Fatalf("clean single-file version should be removable: %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("version still at %s: %v", target, err)
	}
}

func fixtureRuntime(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("DOTNET_ROOT_X64", root)
	for _, framework := range []string{"Microsoft.WindowsDesktop.App", "Microsoft.NETCore.App"} {
		dir := filepath.Join(root, "shared", framework, "10.0.11")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, framework+".deps.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPaperTodoPackageSelection(t *testing.T) {
	s, _ := spec.Get("papertodo")
	const slim, standalone = "PaperTodo-v3.40-win-x64-no-runtime.exe", "PaperTodo-v3.40-win-x64-self-contained.exe"
	for _, tc := range []struct {
		name              string
		runtime, unsigned bool
		variant           spec.PackageVariant
		want              string
	}{
		{"automatic slimmer", true, false, "", slim},
		{"automatic without runtime", false, false, "", standalone},
		{"automatic without slim digest", true, true, "", standalone},
		{"explicit standalone", true, false, spec.PackageStandalone, standalone},
		{"explicit slim", true, false, spec.PackageSlim, slim},
		{"slim needs runtime", false, false, spec.PackageSlim, ""},
		{"slim needs digest", true, true, spec.PackageSlim, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DOTNET_ROOT_X64", t.TempDir())
			if tc.runtime {
				fixtureRuntime(t)
			}
			body := []byte("fixture")
			h := testHost(t, newUpstream(t, []fakeRelease{{Tag: "v3.40", Assets: []fakeAsset{
				{Name: slim, Body: body, Digest: digestOf(body), NoDigest: tc.unsigned},
				{Name: standalone, Body: body, Digest: digestOf(body)},
			}}}))
			h.Variant = tc.variant
			p, err := h.Plan(s, "3.40")
			if tc.want == "" {
				if err == nil {
					t.Fatalf("accepted unavailable choice: %+v", p)
				}
			} else if err != nil || p.Asset != tc.want {
				t.Fatalf("plan = %+v, %v; want %s", p, err, tc.want)
			}
		})
	}
}
