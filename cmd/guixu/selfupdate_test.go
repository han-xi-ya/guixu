package main

import (
	"runtime"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/selfupdate"
	"guixu/internal/ui"
)

func TestSplitRepoURL(t *testing.T) {
	for _, tc := range []struct{ url, owner, repo string }{
		{"https://github.com/han-xi-ya/guixu", "han-xi-ya", "guixu"},
		{"https://github.com/han-xi-ya/guixu/", "han-xi-ya", "guixu"},
		{"http://github.com/a/b", "a", "b"},
		{"https://example.com/x/y", "", ""}, // 非 GitHub 不编 owner/repo
		{"https://github.com/onlyowner", "", ""},
		{"", "", ""},
	} {
		o, r := splitRepoURL(tc.url)
		if o != tc.owner || r != tc.repo {
			t.Errorf("splitRepoURL(%q)=%q,%q 期望 %q,%q", tc.url, o, r, tc.owner, tc.repo)
		}
	}
}

func TestHasSelfPackage(t *testing.T) {
	// 本机是 windows/amd64 才有适用包；命名口径与 release.yml 产出一致。
	isWin := runtime.GOOS == "windows" && runtime.GOARCH == "amd64"
	assets := []artifact.Asset{{Name: "guixu-v0.2.0-windows-x64.exe"}}
	if got := selfupdate.HasSelfPackage(assets); got != isWin {
		t.Errorf("HasSelfPackage=%v，与本机 GOOS/GOARCH 口径不符", got)
	}
	if selfupdate.HasSelfPackage([]artifact.Asset{{Name: "guixu-v0.2.0-source.zip"}}) {
		t.Error("源码包不该算本机可用")
	}
}

func TestClassifySelfUpdate(t *testing.T) {
	rel := func(tag string, draft bool, assets ...string) artifact.Release {
		r := artifact.Release{TagName: tag, Draft: draft}
		for _, a := range assets {
			r.Assets = append(r.Assets, artifact.Asset{Name: a})
		}
		return r
	}
	exe := "guixu-v9.9.9-windows-x64.exe"

	cases := []struct {
		name    string
		rels    []artifact.Release
		current string
		want    ui.UpdateOutcome
	}{
		{"空发布", nil, "0.1.0", ui.UpdateEmptyRelease},
		{"仅草稿", []artifact.Release{rel("v9.9.9", true)}, "0.1.0", ui.UpdateEmptyRelease},
		{"已是最新", []artifact.Release{rel("v0.1.0", false, exe)}, "0.1.0", ui.UpdateUpToDate},
		{"当前更新", []artifact.Release{rel("v0.1.0", false, exe)}, "0.2.0", ui.UpdateUpToDate},
		{"有新版有包", []artifact.Release{rel("v9.9.9", false, exe)}, "0.1.0", ui.UpdateAvailable},
		{"有新版无包", []artifact.Release{rel("v9.9.9", false, "src.zip")}, "0.1.0", ui.UpdateNoSelfPackage},
		{"dev比不了", []artifact.Release{rel("v9.9.9", false, exe)}, "dev", ui.UpdateUncomparable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, detail := classifySelfUpdate(tc.rels, tc.current)
			if got != tc.want {
				t.Errorf("档位=%v 期望 %v（detail=%q）", got, tc.want, detail)
			}
			// 说不清的三档绝不许折成"已是最新"（六档话术硬约束）。
			if !got.GivesVerdict() && got == ui.UpdateUpToDate {
				t.Errorf("%v 不该给新旧结论", got)
			}
		})
	}
}
