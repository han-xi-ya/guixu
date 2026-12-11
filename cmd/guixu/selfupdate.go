package main

// selfupdate.go 把"归墟检查自己的更新"接到与托管软件同一套上游取数上：
// GitHub Releases API 读最新正式版，与注入的 Version 比对，翻成界面六档之一。
//
// 只读发布记录，不下载不安装（关于页边界话术如此）；比对不出的档位
// （dev 构建、野版本号）如实报"无法比较"，绝不折成"已是最新"。

import (
	"fmt"
	"runtime"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/engine"
	"guixu/internal/ui"
)

func selfUpdateCheck() (ui.UpdateOutcome, string) {
	owner, repo := splitRepoURL(repoURL)
	if owner == "" || repo == "" {
		return ui.UpdateUncomparable, "仓库地址解析失败：" + repoURL
	}
	rels, _, err := artifact.New().Releases(owner, repo)
	if err != nil {
		return ui.UpdateUnreachable, err.Error()
	}
	return classifySelfUpdate(rels, Version)
}

// classifySelfUpdate 把发布记录 + 当前版本翻成六档之一（纯函数，测试直打）。
func classifySelfUpdate(rels []artifact.Release, current string) (ui.UpdateOutcome, string) {
	var latest *artifact.Release
	for i := range rels {
		if !rels[i].Draft {
			latest = &rels[i]
			break
		}
	}
	if latest == nil {
		return ui.UpdateEmptyRelease, "仓库还没有正式发布"
	}
	cmp, err := engine.CompareVersions(current, latest.TagName)
	if err != nil {
		return ui.UpdateUncomparable, fmt.Sprintf("当前 %q 与最新 %s 比对不了", current, latest.TagName)
	}
	if cmp >= 0 {
		return ui.UpdateUpToDate, fmt.Sprintf("当前 %s，最新 %s", current, latest.TagName)
	}
	if !hasSelfPackage(latest.Assets) {
		return ui.UpdateNoSelfPackage, fmt.Sprintf("最新 %s 未带本机可用的安装包", latest.TagName)
	}
	return ui.UpdateAvailable, fmt.Sprintf("最新 %s（当前 %s）", latest.TagName, current)
}

// splitRepoURL 从主页 URL 取 owner/repo（只认 github.com，别的地址不编）。
func splitRepoURL(url string) (string, string) {
	slug := strings.TrimPrefix(url, "https://github.com/")
	slug = strings.TrimPrefix(slug, "http://github.com/")
	if slug == url {
		return "", ""
	}
	parts := strings.SplitN(strings.Trim(slug, "/"), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", ""
	}
	return parts[0], parts[1]
}

// hasSelfPackage 认这一版有没有"这台机器能直接用的包"：
// 发布流程产出的 Windows x64 单 exe（guixu-<ver>-windows-x64.exe）。
func hasSelfPackage(assets []artifact.Asset) bool {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return false
	}
	for _, a := range assets {
		n := strings.ToLower(a.Name)
		if strings.HasPrefix(n, "guixu-") && strings.HasSuffix(n, "-windows-x64.exe") {
			return true
		}
	}
	return false
}
