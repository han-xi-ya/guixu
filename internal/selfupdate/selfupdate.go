// Package selfupdate 是归墟**给自己升级**的执行引擎：查发布、取包、校验、落位、交接重启。
//
// 与"检查更新"共享同一套上游取数（internal/artifact：清单只走 api.github.com，
// 字节可走镜像但必须过同一道摘要闸），同一套六档结论（ui.UpdateOutcome 的表
// 是话术单源——本包只搬运归类结果，不自造第二套说法）。
//
// 依赖方向说明：本包 import internal/ui 只为复用 UpdateOutcome 这个**数据契约**
// （六档枚举与其话术表），不画任何界面；仓库地址、当前版本一律由装配层传参，
// 本包不认识 github.com/han-xi-ya/guixu 这个具体仓库。
//
// 三条硬边界（与关于页话术一致）：
//  1. 不校验不落位——下载全程逐字节对官方摘要，不符即删临时件；
//  2. 替换要么全成、要么回滚，绝不半新半旧；
//  3. 不自动重启——重启由机主点按钮或 CLI 显式发起，本包只提供 Relaunch 零件。
package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/engine"
	"guixu/internal/ui"
)

// PackagePattern 是发布流程产出的"这台机器能直接用的包"的资产名式样
// （与 .github/workflows/release.yml 的产出名同口径）。
const PackagePattern = "guixu-*-windows-x64.exe"

// RelaunchEnv 是重启交接的环境变量名：Relaunch 拉起的新实例带着它启动，
// 装配层据此决定"抢不到锁就等旧进程退出"（≤5 秒），而不是误判"另一份在跑"
// 直接退出——两头都没窗口是最坏结果。
const RelaunchEnv = "GUIXU_RELAUNCH"

// ReleaseSource 是取发布清单的上游（*artifact.Client 满足它；测试注入假件）。
type ReleaseSource interface {
	Releases(owner, repo string) ([]artifact.Release, bool, error)
}

// Fetcher 是"下载并逐字节校验"的执行体（*artifact.Client 满足它）：
// 镜像兜底、声明尺寸闸、摘要不符删半成品，全在 artifact.FetchContext 里，
// 与装链共用同一份实现，不在这里重抄。
type Fetcher interface {
	FetchContext(ctx context.Context, a artifact.Asset, wantHex, dst string,
		onProgress func(done, total int64)) (*artifact.Fetched, error)
}

// OutcomeError 是"六档结论里没有可更新"时 Plan 返回的错误：
// 档位与补充话术原样带出，cmd 层薄接（检查按钮与执行链路共用一套归类）。
type OutcomeError struct {
	Outcome ui.UpdateOutcome
	Detail  string
}

func (e *OutcomeError) Error() string {
	if e.Detail == "" {
		return e.Outcome.Text()
	}
	return e.Outcome.Text() + "：" + e.Detail
}

// Plan 是一次自更新的计划：版本、资产、字节数与官方摘要。
type Plan struct {
	// Version 是目标版本（release 的 tag 原文）。
	Version string
	// AssetName 是包的文件名（guixu-vX.Y.Z-windows-x64.exe）。
	AssetName string
	// Size 是上游声明的字节数（0 = 上游没给，下载仍受 Content-Length 与摘要约束）。
	Size int64
	// Digest 是官方 sha256 摘要（已剥 "sha256:" 前缀，小写十六进制）。
	Digest string
	// Asset 是上游资产条目（下载入口与镜像兜底都靠它）。
	Asset artifact.Asset
}

// Classify 把发布记录 + 当前版本翻成六档之一（纯函数，检查按钮的归类单源）。
func Classify(rels []artifact.Release, current string) (ui.UpdateOutcome, string) {
	latest := latestRelease(rels)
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
	if _, ok := selfPackage(latest.Assets); !ok {
		return ui.UpdateNoSelfPackage, fmt.Sprintf("最新 %s 未带本机可用的安装包", latest.TagName)
	}
	return ui.UpdateAvailable, fmt.Sprintf("最新 %s（当前 %s）", latest.TagName, current)
}

// HasSelfPackage 认这一版有没有"这台机器能直接用的包"（归类逻辑的公开门面，测试直打）。
func HasSelfPackage(assets []artifact.Asset) bool {
	_, ok := selfPackage(assets)
	return ok
}

// latestRelease 取第一条非草稿发布（Releases 已按时间倒序）。
func latestRelease(rels []artifact.Release) *artifact.Release {
	for i := range rels {
		if !rels[i].Draft {
			return &rels[i]
		}
	}
	return nil
}

// selfPackage 按资产名式样挑本机适用的单 exe（windows/amd64 之外一律没有）。
//
// 只看名字不要求下载地址：分类档说"有没有这个包"，取不到址是下载环节
// 才暴露的事实（BuildPlan 里有单独的闸），别在归类时把两件事折成一件。
func selfPackage(assets []artifact.Asset) (artifact.Asset, bool) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return artifact.Asset{}, false
	}
	for _, a := range assets {
		if ok, err := artifact.Match(PackagePattern, a.Name); err == nil && ok {
			return a, true
		}
	}
	return artifact.Asset{}, false
}

// BuildPlan 取最新非草稿 release 并挑 windows-x64 资产，产出可执行的更新计划。
//
// 归类复用 Classify：六档里只要不是"有可用更新"，就把档位原样装进 OutcomeError
// 返回（话术单源在 ui 的表里，这里不重写）。此外多加一道闸：
// 资产**必须带官方摘要**——没有可信声明就不配进入下载与落位（红线：无摘要不装）。
func BuildPlan(src ReleaseSource, owner, repo, current string) (Plan, error) {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return Plan{}, fmt.Errorf("仓库地址解析失败，拿不到 owner/repo")
	}
	if src == nil {
		return Plan{}, errors.New("未接入发布源客户端")
	}
	rels, _, err := src.Releases(owner, repo)
	if err != nil {
		return Plan{}, &OutcomeError{Outcome: ui.UpdateUnreachable, Detail: err.Error()}
	}
	outcome, detail := Classify(rels, current)
	if outcome != ui.UpdateAvailable {
		return Plan{}, &OutcomeError{Outcome: outcome, Detail: detail}
	}
	latest := latestRelease(rels)
	asset, ok := selfPackage(latest.Assets)
	if !ok { // Classify 已判过，理论上到不了这里；到了也如实报错，不编计划。
		return Plan{}, &OutcomeError{Outcome: ui.UpdateNoSelfPackage, Detail: detail}
	}
	if strings.TrimSpace(asset.URL) == "" {
		return Plan{}, fmt.Errorf("最新 %s 的 %s 没有下载地址，出不了计划", latest.TagName, asset.Name)
	}
	digest, err := artifact.AssetDigest(asset)
	if err != nil {
		return Plan{}, fmt.Errorf("最新 %s 的 %s 没有可用的官方摘要，拒绝无校验更新", latest.TagName, asset.Name)
	}
	return Plan{
		Version:   latest.TagName,
		AssetName: asset.Name,
		Size:      asset.Size,
		Digest:    digest,
		Asset:     asset,
	}, nil
}

// Download 按计划把包下到 dstDir，全程逐字节对官方摘要（镜像兜底沿用装链口径）。
//
// 摘要不符 / 实收超出声明 / 下断：artifact 层就地删除半成品并报错，
// 这里不重试不掩盖——返回错误时目标路径上**保证没有残留**。
// 返回明文落盘路径与实际字节数（大小话术由调用方经 ledger.SizeText 翻）。
func Download(ctx context.Context, f Fetcher, p Plan, dstDir string) (string, int64, error) {
	if f == nil {
		return "", 0, errors.New("未接入下载客户端")
	}
	if strings.TrimSpace(p.Digest) == "" {
		return "", 0, artifact.ErrNoDigest
	}
	base := filepath.Base(strings.TrimSpace(p.AssetName))
	if base == "." || base == string(filepath.Separator) || base == "" {
		return "", 0, fmt.Errorf("资产名不合法，落不了盘：%q", p.AssetName)
	}
	dst := filepath.Join(dstDir, base)
	got, err := f.FetchContext(ctx, p.Asset, p.Digest, dst, nil)
	if err != nil {
		// FetchContext 每个源失败都清过一次半成品；这里再兜一道，
		// 保证"Download 返回错误 ⇒ 盘上没有那个文件"对外成立。
		_ = os.Remove(dst)
		return "", 0, err
	}
	return got.Path, got.Bytes, nil
}

// OldPath 是当前 exe 让位后的暂存名（<exe>.old）。
func OldPath(exePath string) string { return exePath + ".old" }

// Cleanup 删除上次更新残留的 <exe>.old（启动早期调用；失败静默——
// 文件仍被别的进程攥着不碍本版的事，下次启动再试）。
func Cleanup(exePath string) {
	if exePath == "" {
		return
	}
	_ = os.Remove(OldPath(exePath))
}
