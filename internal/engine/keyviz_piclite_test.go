package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"guixu/internal/spec"
)

func TestKeyvizPicLitePortableInstall(t *testing.T) {
	for _, tc := range []struct {
		id, tag, zip, exe, installer, wrongZip string
		pre                                    bool
		required                               []string
	}{
		{"keyviz", "v2.0.0a3", "keyviz-v2.0.0a3-windows.zip", "keyviz.exe", "", "keyviz-v2.0.0a2-windows.zip", true, nil},
		{"piclite", "v2.2.7", "PicLite-Windows-x64-portable.zip", "PicLite.exe", "PicLite_2.2.7_x64_en-US.msi", "PicLite-Windows-arm64-portable.zip", false, []string{"portable.txt"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s, ok := spec.Get(tc.id)
			if !ok {
				t.Fatal("未登记")
			}
			files := map[string]string{tc.exe: "inert"}
			for _, name := range tc.required {
				files[name] = name
			}
			body := portableZip(t, files)
			rels := oneRelease(tc.tag, tc.zip, body)
			rels[0].Pre = tc.pre
			for _, name := range []string{tc.installer, tc.wrongZip} {
				if name == "" {
					continue
				}
				rels[0].Assets = append(rels[0].Assets, fakeAsset{Name: name, Body: body, Digest: digestOf(body)})
			}
			h := testHost(t, newUpstream(t, rels))
			p, err := h.Install(s, NormalizeVersion(tc.tag), false)
			if err != nil {
				t.Fatal(err)
			}
			if p.Asset != tc.zip || p.ExeSHA256 != hexOf([]byte("inert")) {
				t.Fatalf("错误的安装来源或锚点: %+v", p)
			}
			for _, name := range tc.required {
				if b, err := os.ReadFile(filepath.Join(p.To, name)); err != nil || string(b) != name {
					t.Fatalf("便携包缺少 %s: %v", name, err)
				}
			}
			if len(tc.required) == 0 {
				return
			}
			delete(files, tc.required[0])
			incomplete := oneRelease(tc.tag, tc.zip, portableZip(t, files))
			incomplete[0].Pre = tc.pre
			h = testHost(t, newUpstream(t, incomplete))
			if _, err := h.Install(s, NormalizeVersion(tc.tag), false); err == nil {
				t.Fatal("接受了缺少运行库或便携标记的安装")
			}
		})
	}
}

// 取自 mularahul/keyviz 和 amiaoapp/PicLite 的发布元数据；
// 保留影响选择的资产顺序，在本地模拟 API，不下载或执行上游程序。
func TestKeyvizPicLiteRemoteReleases(t *testing.T) {
	for _, tc := range []struct {
		id, tag, want, reason string
		others                []string
		pre, missing          bool
	}{
		{"keyviz", "v2.1.2", "keyviz_2.1.2_windows.msi", "", []string{"keyviz_2.1.2_macos.dmg"}, false, false},
		{"keyviz", "v2.0.0a3", "keyviz-v2.0.0a3-windows.zip", "", []string{"keyviz-2.0.0a3-macos.dmg"}, true, false},
		{"keyviz", "v2.0.0a2", "keyviz-v2.0.0a2-windows.zip", "SHA-256", []string{"keyviz-v2.0.0a2-linux.zip"}, true, true},
		{"keyviz", "v1.0.6", "keyviz-v1.0.6-portable.zip", "匹配式", nil, false, true},
		{"piclite", "v2.2.7", "PicLite-Windows-x64-portable.zip", "", []string{"PicLite-Windows-arm64-portable.zip", "PicLite_2.2.7_x64_en-US.msi"}, false, false},
		{"piclite", "v1.5.1", "PicLite_1.5.1_x64_en-US.msi", "MSI 安装器", []string{"PicLite_1.5.1_arm64_en-US.msi"}, false, false},
	} {
		t.Run(tc.id+"/"+tc.tag, func(t *testing.T) {
			s, _ := spec.Get(tc.id)
			r := fakeRelease{Tag: tc.tag, Pre: tc.pre}
			for _, name := range tc.others {
				r.Assets = append(r.Assets, fakeAsset{Name: name})
			}
			a := fakeAsset{Name: tc.want, NoDigest: tc.missing}
			if !tc.missing {
				a.Digest = digestOf(nil)
			}
			r.Assets = append(r.Assets, a)
			h := testHost(t, newUpstream(t, []fakeRelease{r}))
			list, err := h.ListRemote(s)
			if err != nil || len(list.Rows) != 1 {
				t.Fatalf("ListRemote: %+v, %v", list, err)
			}
			row := list.Rows[0]
			if row.Asset != tc.want || (tc.reason == "") != (row.BlockedNote == "") ||
				(tc.reason != "" && !strings.Contains(row.BlockedNote, tc.reason)) {
				t.Fatalf("错误的资产或拒因：%+v", row)
			}
			if _, err := h.Plan(s, row.Version); (err == nil) != (tc.reason == "") {
				t.Fatalf("版本表与安装计划不一致：%v", err)
			}
		})
	}
}

// keyviz 的远程版本面（形状取自上游 mulaRahul/keyviz 实测）：2.1.x 只发 MSI（归墟
// 走管理安装解出便携落位，可装），2.0.0a3 是带官方摘要的预发布便携 ZIP（legacy
// 匹配式照样可装）。这一家的 spec 只声明 stable 通道 —— 预发布版照样要能被选为
// 安装目标；而"这一家的最新"以可装的正式版 2.1.2 为准。
func TestKeyvizRemotePrereleaseIsInstallTarget(t *testing.T) {
	s, ok := spec.Get("keyviz")
	if !ok {
		t.Fatal("未登记")
	}
	body := portableZip(t, map[string]string{
		"keyviz.exe": "MZ", "flutter_windows.dll": "FL", "data/icudtl.dat": "ICU",
	})
	zip := fakeAsset{Name: "keyviz-v2.0.0a3-windows.zip", Body: body, Digest: digestOf(body)}
	rels := []fakeRelease{
		{Tag: "v2.1.2", Assets: []fakeAsset{
			{Name: "keyviz_2.1.2_macos.dmg", Body: body, Digest: digestOf(body)},
			{Name: "keyviz_2.1.2_windows.msi", Body: body, Digest: digestOf(body)},
		}},
		{Tag: "v2.0.0a3", Pre: true, Assets: []fakeAsset{
			{Name: "keyviz-2.0.0a3-macos.dmg", Body: body, Digest: digestOf(body)}, zip,
		}},
		{Tag: "v2.0.0a2", Pre: true, Assets: []fakeAsset{
			{Name: "keyviz-v2.0.0a2-windows.zip", Body: body, NoDigest: true},
		}},
		{Tag: "v2.0.0a", Pre: true, Assets: []fakeAsset{
			{Name: "keyviz_v2.0.0a_arm64.dmg", Body: body, NoDigest: true},
			{Name: "keyviz_v2.0.0a_windows.zip", Body: body, NoDigest: true},
		}},
	}
	h := testHost(t, newUpstream(t, rels))
	list, err := h.ListRemote(s)
	if err != nil || list.Err != "" {
		t.Fatalf("ListRemote: %v %s", err, list.Err)
	}
	byTag := map[string]RemoteRow{}
	for _, r := range list.Rows {
		byTag[r.Tag] = r
	}
	if len(list.Rows) != len(rels) {
		t.Fatalf("行数=%d，每条发布都要出行：%v", len(list.Rows), list.Rows)
	}
	if want := []string{"v2.1.2", "v2.0.0a3", "v2.0.0a2", "v2.0.0a"}; true {
		for i, tag := range want {
			if list.Rows[i].Tag != tag {
				t.Fatalf("第 %d 行=%s，期望 %s（远程版本表要按版本从新到旧）", i, list.Rows[i].Tag, tag)
			}
		}
	}
	r := byTag["v2.0.0a3"]
	if !r.Installable() || !r.Pre || r.Version != "2.0.0a3" ||
		r.Asset != zip.Name || r.DigestText != "官方摘要" || r.FormText != "便携 zip" {
		t.Fatalf("预发布可装包被判错了：%+v", r)
	}
	if got := byTag["v2.1.2"]; !got.Installable() || got.Asset != "keyviz_2.1.2_windows.msi" ||
		got.FormText != "msi 安装包" || got.DigestText != "官方摘要" {
		t.Errorf("2.1.2 的 MSI 该走管理安装可装，实际：%+v", got)
	}
	if got := byTag["v2.0.0a2"]; got.Installable() || !strings.Contains(got.BlockedNote, "官方摘要") {
		t.Errorf("无摘要的预发布应只报摘要闸，实际：%q", got.BlockedNote)
	}
	if got := byTag["v2.0.0a"]; got.Asset != "keyviz_v2.0.0a_windows.zip" || got.ArchText != "—" {
		t.Errorf("没匹配上时该报最接近能装的 windows 包，实际 asset=%q 架构=%q", got.Asset, got.ArchText)
	}
	if v, _, err := h.Latest(s); err != nil || v != "2.1.2" {
		t.Errorf("Latest=%q, %v；MSI 可装后最新应为正式版 2.1.2，预发布不再顶上", v, err)
	}
	if p, err := h.Plan(s, "2.1.2"); err != nil || p.Asset != "keyviz_2.1.2_windows.msi" {
		t.Errorf("点名装 2.1.2 的 MSI 失败：%+v %v", p, err)
	}
	p, err := h.Plan(s, "2.0.0a3")
	if err != nil || p.Asset != zip.Name || p.SHA256 != hexOf(body) {
		t.Errorf("点名装预发布版失败：%+v %v", p, err)
	}
}
