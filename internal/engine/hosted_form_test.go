package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/spec"
	"guixu/internal/unpack"
)

// Test-only specs and release filenames mirror pbatard/rufus and fatedier/frp.
// The localhost server supplies fixture bytes and their SHA-256, not production
// binaries or independently authenticated release metadata. Nothing is launched.
func TestBareExeHostedEndToEnd(t *testing.T) {
	s := spec.GitHubPortable{
		ID: "rufus", NameCN: "Rufus", Owner: "pbatard", Repo: "rufus",
		AssetKind: "bareExe", AssetPattern: "rufus-*p.exe", Exe: "rufusp.exe",
	}.Spec()
	body := []byte("MZ single file fixture; not runnable")
	const asset = "rufus-4.6p.exe"
	releases := []fakeRelease{
		{Tag: "v4.7", Assets: []fakeAsset{{Name: "setup-4.7p.exe", Digest: digestOf(body), Body: body}}},
		{Tag: "v4.6", Assets: []fakeAsset{
			{Name: "rufus-4.6.exe", Digest: digestOf([]byte("standard")), Body: []byte("standard")},
			{Name: asset, Digest: digestOf(body), Body: body},
		}},
	}
	for _, keep := range []bool{false, true} {
		t.Run("keep="+strconv.FormatBool(keep), func(t *testing.T) {
			h := testHost(t, newUpstream(t, releases))
			h.KeepZip = keep
			list, err := h.ListRemote(s)
			if err != nil || len(list.Rows) != 2 || list.Rows[0].Installable() || !list.Rows[1].Installable() {
				t.Fatalf("list: %+v, %v", list, err)
			}
			p, err := h.Install(s, "", false)
			if err != nil {
				t.Fatal(err)
			}
			if p.Version != "4.6" || p.Files != 1 || p.HostedBytes != int64(len(body)) || p.ExeSHA256 != hexOf(body) {
				t.Fatalf("placement: %+v", p)
			}
			// Rufus uses the lowercase p in its executable name to select portable mode.
			if s.Process.Exe != "rufusp.exe" {
				t.Fatalf("portable launch target: %q", s.Process.Exe)
			}
			got, err := os.ReadFile(filepath.Join(p.To, s.Process.Exe))
			if err != nil || string(got) != string(body) {
				t.Fatalf("anchor: %q, %v", got, err)
			}
			got, err = os.ReadFile(filepath.Join(h.cacheDir(), asset))
			if keep && (err != nil || string(got) != string(body)) || !keep && !os.IsNotExist(err) {
				t.Fatalf("cache: %q, %v", got, err)
			}
			book, err := ledger.ReadOwnLedger(h.OwnRoot)
			if err != nil || book.Entries[s.ID] == nil {
				t.Fatalf("ledger: %v, %v", book, err)
			}
			rec := book.Entries[s.ID].Takeovers["4.6"]
			if rec.Kind != ledger.KindFetch || rec.Asset != asset || rec.ExeSHA256 != hexOf(body) || rec.ZipSHA256 != rec.ExeSHA256 {
				t.Fatalf("receipt: %+v", rec)
			}
		})
	}
}

func TestFrpcHostedWrappedZip(t *testing.T) {
	s := spec.Spec{
		ID: "frpc", Source: spec.Source{Kind: "Github", Owner: "fatedier", Name: "frp"},
		Asset:  spec.AssetRule{Kind: "zip", Pattern: "frp_*_windows_amd64.zip"},
		Layout: spec.Layout{Anchor: "frpc.exe"}, Process: spec.ProcessRule{Exe: "frpc.exe"},
		Update: spec.UpdateRule{RequireOfficialDigest: true},
	}
	const prefix = "frp_0.61.1_windows_amd64"
	const client = "MZ fixture client"
	body := portableZip(t, map[string]string{
		prefix + "/frpc.exe": client, prefix + "/frps.exe": "MZ fixture server",
		prefix + "/frpc.toml": "serverAddr = 'localhost'",
	})
	h := testHost(t, newUpstream(t, oneRelease("v0.61.1", prefix+".zip", body)))
	p, err := h.Install(s, "", false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(p.To, s.Process.Exe))
	if err != nil || string(got) != client || p.Files != 3 || p.SHA256 != hexOf(body) || p.ExeSHA256 != hexOf([]byte(client)) {
		t.Fatalf("wrapped CLI placement: %+v, anchor %q, %v", p, got, err)
	}
}

func TestUnsupportedHostedForm(t *testing.T) {
	s := airsnipSpec(t)
	s.Process.DataRelocate = ""
	h := testHost(t, newUpstream(t, oneRelease("v1.0", "a.zip", []byte("fixture"))))
	for _, kind := range []string{"msix", "nsis", "rar5", "7z"} {
		s.Asset.Kind = kind
		if _, err := h.Install(s, "", false); !errors.Is(err, unpack.ErrUnsupportedKind) {
			t.Fatalf("%s install: %v", kind, err)
		}
		if _, _, err := h.Latest(s); !errors.Is(err, unpack.ErrUnsupportedKind) {
			t.Fatalf("%s latest: %v", kind, err)
		}
		rows, err := h.ListRemote(s)
		if err != nil || len(rows.Rows) != 1 || rows.Rows[0].Installable() {
			t.Fatalf("%s list: %+v, %v", kind, rows, err)
		}
	}
}

func TestBareExeRejectsUnsafePlacement(t *testing.T) {
	for _, tc := range []struct{ id, tag, asset, anchor string }{
		{"../escape", "v1", "app.exe", "app.exe"},
		{"app", "../escape", "app.exe", "app.exe"},
		{"app", "v1", "../escape.exe", "app.exe"},
		{"app", "v1", "app.exe", "../escape.exe"},
		{"app", "v1", "C:stream.exe", "app.exe"},
	} {
		s := airsnipSpec(t)
		s.ID, s.Layout.Anchor, s.Asset.Kind, s.Asset.Pattern = tc.id, tc.anchor, "bareExe", "*.exe"
		body := []byte("MZ")
		h := testHost(t, newUpstream(t, []fakeRelease{{Tag: tc.tag, Assets: []fakeAsset{
			{Name: tc.asset, Body: body, Digest: digestOf(body)},
		}}}))
		if _, err := h.Plan(s, ""); err == nil {
			t.Errorf("accepted unsafe placement %+v", tc)
		}
	}
}
