package engine

import (
	"os"
	"path/filepath"
	"testing"

	"guixu/internal/spec"
)

func TestCrossDeskPortableInstall(t *testing.T) {
	s, ok := spec.Get("crossdesk")
	if !ok || s.Hidden {
		t.Fatal("CrossDesk 未在默认目录中登记")
	}
	const version = "1.7.9-1-20261209"
	const tag = "v" + version
	const name = "crossdesk-win-x64-portable-" + tag + ".zip"
	// 资产名取自上游发布；临时包内只有不可执行文字，不启动软件。
	body := portableZip(t, map[string]string{"CrossDesk.exe": "portable fixture"})
	assets := []fakeAsset{
		{Name: "crossdesk-win-x64-" + tag + ".exe", Body: []byte("installer")},
		{Name: "crossdesk-win-x86-portable-" + tag + ".zip", Body: []byte("x86")},
		{Name: name, Body: body, Digest: digestOf(body)},
	}
	h := testHost(t, newUpstream(t, []fakeRelease{
		{Tag: "latest", Assets: assets}, {Tag: tag, Assets: assets},
	}))
	list, err := h.ListRemote(s)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, r := range list.Rows {
		switch r.Tag {
		case "latest":
			if r.Installable() {
				t.Fatal("滚动合集被当作版本")
			}
		case tag:
			found = r.Installable() && r.Asset == name
		}
	}
	if !found {
		t.Fatalf("未选中官方 x64 便携包：%+v", list.Rows)
	}
	p, err := h.Install(s, version, false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(p.To, "CrossDesk.exe"))
	if err != nil || string(got) != "portable fixture" {
		t.Fatalf("便携程序未正确落位：%q，%v", got, err)
	}
}
