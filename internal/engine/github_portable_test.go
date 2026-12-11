package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 发布名与包装目录沿用 BurntSushi/ripgrep；包体是不可执行的本地夹具。
func TestGitHubPortableInstallAndUpdate(t *testing.T) {
	s := spec.GitHubPortable{
		ID: "ripgrep", Owner: "BurntSushi", Repo: "ripgrep",
		AssetKind: "zip", AssetPattern: "ripgrep-*-x86_64-pc-windows-msvc.zip", Exe: "rg.exe",
	}.Spec()

	release := func(version string) (fakeRelease, []byte) {
		dir := "ripgrep-" + version + "-x86_64-pc-windows-msvc"
		body := portableZip(t, map[string]string{dir + "/rg.exe": "fixture " + version})
		return fakeRelease{Tag: version, Assets: []fakeAsset{
			{Name: dir + ".zip", Body: body, Digest: digestOf(body)},
		}}, body
	}
	old, body := release("14.1.0")
	newer, _ := release("14.1.1")
	h := testHost(t, newUpstream(t, []fakeRelease{newer, old}))

	p, err := h.Install(s, old.Tag, false)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(h.OwnRoot, "versions", s.ID, old.Tag)
	got, err := os.ReadFile(filepath.Join(dir, "rg.exe"))
	if err != nil || string(got) != "fixture 14.1.0" || p.To != dir {
		t.Fatalf("安装落位 %q：主程序 %q，错误 %v", p.To, got, err)
	}
	book, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		t.Fatal(err)
	}
	entry := book.Entries[s.ID]
	if entry == nil || len(entry.Versions) != 1 || entry.Versions[0] != old.Tag {
		t.Fatalf("已安装版本：%+v", entry)
	}
	rec := entry.Takeovers[old.Tag]
	if rec.Kind != ledger.KindFetch || rec.Tag != old.Tag || rec.Asset != old.Assets[0].Name ||
		rec.ZipSHA256 != hexOf(body) || rec.ExeSHA256 != hexOf(got) {
		t.Fatalf("安装凭据：%+v", rec)
	}
	update, err := (Updater{H: h}).checkSpec(s, entry.Versions[0])
	if err != nil || update.Kind != UpdateAvailable || update.Version != newer.Tag {
		t.Fatalf("更新检查：%+v，错误 %v", update, err)
	}
}
