package engine

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// md5HexOf 算一份字节的官方 MD5 样式串（假上游用）。
func md5HexOf(b []byte) string { s := md5.Sum(b); return hex.EncodeToString(s[:]) }

// readLedger 读回账本（这组判据共用）。
func readLedger(t *testing.T, h *Host) *ledger.OwnLedger {
	t.Helper()
	led, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		t.Fatal(err)
	}
	return led
}

// 果核看图官网清单实测只发 MD5（2026-12-16）：登记了 MD5OnlyDigest 特例位的
// 压缩包装家按官方 MD5 入围下载；**没登记的家 MD5-only 依旧不可装**。
func TestSitePortableReleaseDigest(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sha256     string
		quirk      bool
		allow      bool
		wantDigest string
		wantAlgo   string
	}{
		{"MD5 only，特例位开", "", true, true, strings.Repeat("a", 32), "md5"},
		{"MD5 only，没开特例位照拒", "", false, false, "", ""},
		{"MD5 mislabeled SHA256", strings.Repeat("a", 32), true, false, "", ""},
		{"official SHA256", strings.Repeat("b", 64), true, true, strings.Repeat("b", 64), "sha256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const zipName = "GuoheView_v3.5.0.132-便携版.zip"
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/release" {
					http.NotFound(w, r)
					return
				}
				files := []map[string]any{}
				for _, name := range []string{"GuoheView_v3.5.0.132-安装包.exe", zipName} {
					files = append(files, map[string]any{"name": name, "url": "https://" + r.Host + "/download", "size": 300, "md5": strings.Repeat("a", 32), "sha256": tc.sha256})
				}
				json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
					"channel": "stable", "version": "3.5.0", "version_code": 132, "files": files,
				}})
			}))
			defer server.Close()
			s, ok := spec.Get("guoheview")
			if !ok {
				t.Fatal("missing spec")
			}
			s.Quirks.MD5OnlyDigest = tc.quirk
			s.Source.FeedURL = server.URL + "/release"
			h := &Host{OwnRoot: t.TempDir(), Art: &artifact.Client{HTTPClient: server.Client()}}
			list, err := h.ListRemote(s)
			if err != nil || list.Err != "" || len(list.Rows) != 1 {
				t.Fatalf("remote: %+v, %v", list, err)
			}
			row := list.Rows[0]
			if row.Version != "3.5.0.132" || row.Asset != zipName || row.Installable() != tc.allow {
				t.Fatalf("wrong portable release: %+v", row)
			}
			plan, err := h.Plan(s, row.Version)
			if tc.allow {
				if err != nil || plan.SHA256 != tc.wantDigest || plan.DigestAlgo != tc.wantAlgo {
					t.Fatalf("official digest: %+v, %v", plan, err)
				}
				if tc.wantAlgo == "md5" && row.DigestText != "官方摘要（MD5）" {
					t.Errorf("弱一档可信度没如实标：%q", row.DigestText)
				}
			} else if err == nil || row.DigestHex != "" {
				t.Fatalf("accepted weak checksum: %+v", row)
			}
		})
	}
}

// 弱摘要家的整链：下载按官方 MD5 校验；**账本记实测 SHA-256 + 官方 MD5 留痕**
// （install-receipt 的 64 位闸靠的就是前者）。
func TestSiteMD5InstallChain(t *testing.T) {
	body := portableZip(t, map[string]string{"GuoheView/GuoheView.exe": "MZ fake"})
	sum := md5HexOf(body)
	mux := http.NewServeMux()
	mux.HandleFunc("/release", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"channel": "stable", "version": "3.5.0", "version_code": 132,
			"files": []map[string]any{{"name": "GuoheView_v3.5.0.132-便携版.zip",
				"url": "https://" + r.Host + "/download", "size": len(body), "md5": sum}},
		}})
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	s, ok := spec.Get("guoheview")
	if !ok {
		t.Fatal("missing spec")
	}
	s.Source.FeedURL = server.URL + "/release"
	h := testHost(t, &artifact.Client{HTTPClient: server.Client(), Mirrors: []string{""}})
	h.OwnRoot = t.TempDir()
	plan, err := h.Install(s, "", false)
	if err != nil {
		t.Fatalf("MD5 特例家装机失败：%v", err)
	}
	if plan.SHA256 != sum || plan.DigestAlgo != "md5" {
		t.Fatalf("计划摘要档不对：%+v", plan)
	}
	if !strings.EqualFold(plan.MeasuredSHA256, hexOf(body)) {
		t.Errorf("实测 SHA-256 不对：%s vs %s", plan.MeasuredSHA256, hexOf(body))
	}
	led := readLedger(t, h)
	rec := led.Entries[s.ID].Takeovers["3.5.0.132"]
	if rec.ZipSHA256 != hexOf(body) {
		t.Errorf("账本的包摘要应记实测 SHA-256：%s", rec.ZipSHA256)
	}
	if rec.UpstreamDigest != "md5:"+sum {
		t.Errorf("官方 MD5 没留痕：%q", rec.UpstreamDigest)
	}
	if rec.ExeSHA256 == "" {
		t.Error("主程序自哈希缺失（install-receipt 会红）")
	}
}

// 篡改包必须撞 MD5 闸：删半成品、不落位、不记账。
func TestSiteMD5TamperedBodyRejected(t *testing.T) {
	body := portableZip(t, map[string]string{"GuoheView/GuoheView.exe": "MZ fake"})
	mux := http.NewServeMux()
	mux.HandleFunc("/release", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"channel": "stable", "version": "3.5.0", "version_code": 132,
			"files": []map[string]any{{"name": "GuoheView_v3.5.0.132-便携版.zip",
				"url": "https://" + r.Host + "/download", "size": len(body),
				"md5": "00000000000000000000000000000000"}}, // 官方值与实际字节不符
		}})
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) { w.Write(body) })
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	s, _ := spec.Get("guoheview")
	s.Source.FeedURL = server.URL + "/release"
	h := testHost(t, &artifact.Client{HTTPClient: server.Client(), Mirrors: []string{""}})
	h.OwnRoot = t.TempDir()
	if _, err := h.Install(s, "", false); err == nil ||
		!strings.Contains(err.Error(), "摘要") {
		t.Fatalf("摘要不符却被当成装成功：%v", err)
	}
	led := readLedger(t, h)
	if e := led.Entries[s.ID]; e != nil && len(e.Versions) != 0 {
		t.Errorf("校验失败的包落账了：%+v", e)
	}
	noStray(t, h, s.ID)
}
