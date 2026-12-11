package engine

import (
	"strings"
	"testing"

	"guixu/internal/spec"
)

func TestUpdateDistinguishesUnsupportedFormFromMissingCandidate(t *testing.T) {
	s := airsnipSpec(t)
	u := Updater{H: testHost(t, newUpstream(t, oneRelease("v2.0", "unrelated.txt", []byte("fixture"))))}
	s.Asset.Kind = "msix"
	r, err := u.checkSpec(s, "1.0")
	if err != nil || r.Kind != UpdateUnsupported || !strings.Contains(r.Reason, s.Asset.Kind) {
		t.Fatalf("unsupported package: %+v, %v", r, err)
	}

	s.Asset.Kind = "zip"
	r, err = u.checkSpec(s, "1.0")
	if err != nil || r.Kind != UpdateFailed || r.Reason == "" {
		t.Fatalf("supported package with no matching release asset: %+v, %v", r, err)
	}
}

func TestCachedUpdateKeepsProvenance(t *testing.T) {
	for _, tc := range []struct {
		active string
		kind   UpdateKind
		target string
	}{
		{"", UpdateAvailable, "2.0"},
		{"1.0", UpdateAvailable, "2.0"},
		{"2.0", UpdateNone, ""},
	} {
		r, err := compareUpdate("v2.0", tc.active, true)
		if err != nil || r.Kind != tc.kind || r.Version != tc.target || !strings.Contains(r.Reason, "旧缓存") {
			t.Errorf("active %q: %+v, %v", tc.active, r, err)
		}
	}
}

// 判据：keyviz 这种上游（标签是 v2.0.0a3 这类直接缀字母版次的预发布，2.1.x 只发
// MSI）更新检查必须给出"有新版/已是最新"，不许退化成"检查失败"；MSI 走管理安装
// 可装之后，"有新版"必须指向 2.1.2 而不是停在预发布。
func TestUpdateHandlesAlphaSuffixTags(t *testing.T) {
	s, ok := spec.Get("keyviz")
	if !ok {
		t.Fatal("未登记")
	}
	body := portableZip(t, map[string]string{
		"keyviz.exe": "MZ", "flutter_windows.dll": "FL", "data/icudtl.dat": "ICU",
	})
	rels := []fakeRelease{
		{Tag: "v2.1.2", Assets: []fakeAsset{{Name: "keyviz_2.1.2_windows.msi", Body: body, Digest: digestOf(body)}}},
		{Tag: "v2.0.0a2", Pre: true, Assets: []fakeAsset{{Name: "keyviz-v2.0.0a2-windows.zip", Body: body, Digest: digestOf(body)}}},
		{Tag: "v2.0.0a3", Pre: true, Assets: []fakeAsset{{Name: "keyviz-v2.0.0a3-windows.zip", Body: body, Digest: digestOf(body)}}},
	}
	u := Updater{H: testHost(t, newUpstream(t, rels))}
	for _, tc := range []struct {
		active, want string
		kind         UpdateKind
	}{
		{"2.1.2", "", UpdateNone}, // MSI 时代：可装的正式版就是最高一档
		{"2.0.0a3", "2.1.2", UpdateAvailable},
		{"2.0.0a2", "2.1.2", UpdateAvailable},
		{"1.0.6", "2.1.2", UpdateAvailable},
	} {
		r, err := u.checkSpec(s, tc.active)
		if err != nil || r.Kind != tc.kind || r.Version != tc.want {
			t.Errorf("active=%q: %+v, %v；期望 %v %q", tc.active, r, err, tc.kind, tc.want)
		}
	}
}
