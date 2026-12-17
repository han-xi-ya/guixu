package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
	"guixu/internal/unpack"
)

// 本文件是**归墟自己托管**的装链：取数 → 校验 → 解包 → 落位 → 记账。
//
// # 与 adopt.go 的分工（一条是迁移，一条是托管）
//
//	adopt  从盘上已有的副本搬进来 —— **一次性迁移工具**，用完就该退役；
//	host   从上游取数装进来 —— **归墟自己的托管**，是长期能力。
//
// 机主 2026-12-08 定的口径：**运行时零依赖旧实现，所有功能自己实现**。
// 所以"装"的正文是这里，不是 adopt：adopt 找的是旧数据根，那条路在旧实现
// 消失后自然断掉；本文件只依赖上游发布页与归墟自己的家。
//
// # 五道闸，每一道都对应一个真出过事的形态
//
//	① 无官方摘要 ⇒ 不入围（artifact.Candidates）
//	② 下载字节与官方摘要不符 ⇒ 就地删除，绝不落位（artifact.Fetch）
//	③ 实收超过上游声明的尺寸 ⇒ 断流（同上）
//	④ zip 里的 ZipSlip / 炸弹 / 非常规条目 ⇒ 拒解（unpack.Zip）
//	⑤ 解出来没有锚点 ⇒ 不算装上，临时目录清理走人（本文件）
//
// 落位一律走"临时目录 + 复核 + 原子改名"，任何一步失败都不在归墟家里留半成品
// （旧实现现场那枚 `flclash_0.8.98.removing-<ts>` 空目录就是没做这一步留下的）。
//
// # 崩溃/断电的半态回收（失败能自清 ≠ 进程被打断也能自清）
//
// 失败路径上的清理全靠 defer；进程被杀在任意一步，现场会留下：
//
//	下载中崩      → cache 里的 `.download-*` 孤儿临时件
//	解包后崩      → versions/<id>/ 下的 `<版本>.tmp-*` 半成品目录
//	记账前崩      → 版本目录**已改名落位、账上却没登记**（CommitPlacement 先改名后写账，
//	                崩溃正好落在两步之间）
//
// 装链整体跑在账本写锁（WithOwnWrite）里，跨进程互斥：走到 place 时现场不可能
// 还活着另一台归墟，上述三类残骸必属死单，回收它们不会误伤活人。回收口径见
// checkExisting 与 reclaim* 一组函数：脏落位不算装、回收后重跑整条链；
// 回收本身失败就地报错，绝不带着半态往下走，也不折成"已清干净"。

// ErrDigestDrift 表示"同一个版本号，上游给了不同的摘要"。
//
// 为什么这是件要单独报错的事：版本号相同而字节不同，意味着上游**重发过**
// （或者某个源在骗我们）。此时若默默覆盖，账上的摘要与盘上的文件就对不上了；
// 若默默不装，机主会以为"已经装了这版"。只有一条路：报出来，让人判。
var ErrDigestDrift = errors.New("同一版本号的上游摘要与账上记的不一致")

// DigestDriftError 带着两个摘要，好让人当场比对。
type DigestDriftError struct {
	ID       string
	Version  string
	Book     string // 账上记的官方摘要
	Upstream string // 这次从上游 API 读到的
}

func (e *DigestDriftError) Error() string {
	return fmt.Sprintf("%s：%s 账上记的摘要 %s…，上游现在给的是 %s… —— 上游重发过还是某个源在使坏？"+
		"归墟不自动覆盖已落位的版本，请机主裁定后再动",
		e.ID, e.Version, short(e.Book), short(e.Upstream))
}

// Unwrap 让 errors.Is(err, ErrDigestDrift) 成立。
func (e *DigestDriftError) Unwrap() error { return ErrDigestDrift }

func short(h string) string {
	if len(h) <= 12 {
		return h
	}
	return h[:12]
}

// Host 是"自己托管"的执行体。
type Host struct {
	// OwnRoot 是归墟自己的数据根（唯一落位去处）。
	OwnRoot string
	// Art 是取数客户端（清单只走 api.github.com，镜像只搬字节）。
	Art        *artifact.Client
	OnDownload Reporter
	// DownloadContext applies only to this Host's install operation.
	DownloadContext context.Context
	// KeepZip 为真时装完保留下载下来的 zip（默认删：托管要的是落位，不是缓存）。
	KeepZip bool
	// Now 注入时钟（测试要确定性）。
	Now func() time.Time
	// SwitchVariant opts in to replacing an idle single-file install with another package of the same version.
	SwitchVariant bool
	Variant       spec.PackageVariant
}

// DefaultHost 按当前数据根造一个执行体。
//
// 清单缓存落盘到 <root>/cache/releases.json：重启不再冷启动全量重拉（匿名配额
// 60 次/小时扛不住 23 家托管）；token 由 artifact.New() 从 GITHUB_TOKEN 读入，不落盘。
func DefaultHost() *Host {
	art := artifact.New()
	art.CacheFile = dataroot.ReleasesCacheFile()
	return &Host{OwnRoot: dataroot.Root(), Art: art}
}

// cacheDir 是下载缓存目录（在归墟自己家里，不借别人的临时区）。
func (h *Host) cacheDir() string { return dataroot.CacheDirIn(h.OwnRoot) }

func (h *Host) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// InstallPlan 是一次装机的计划/结果（dry-run 与真装共用一个形状）。
type InstallPlan struct {
	ID      string
	Version string
	Tag     string
	Asset   string
	URL     string
	// SHA256 是上游官方摘要（剥掉算法前缀）。
	SHA256 string
	// DigestAlgo 是官方摘要的算法（"sha256" 或空 = 默认闸；"md5" = 弱摘要特例家，
	// 下载按官方 MD5 校验、落账记实测 SHA-256，见 spec.Quirks.MD5OnlyDigest）。
	DigestAlgo string
	// MeasuredSHA256 只有弱摘要特例家有值：下载时实测的 SHA-256（落账用它）。
	MeasuredSHA256 string
	// Bytes 是**上游包**的字节数（下载量）；HostedBytes 是解包落位后的字节数。
	// 两个数分开记：混着一个数，"包多大"与"装了多大"就说不清了。
	Bytes       int64
	HostedBytes int64
	// To 是归墟里的落位目录。
	To string
	// Files 与 ExeSHA256 只有真装完才有值。
	Files     int
	ExeSHA256 string
	ExeRel    string
	// FromCache 表示这次清单读的是旧缓存（网络不通时降级）。
	FromCache bool
	DryRun    bool
	Done      bool
}

// String 给人看的一行计划/结果。
func (p *InstallPlan) String() string {
	verb := "将要装"
	if p.Done {
		verb = "已装"
	}
	cache := ""
	if p.FromCache {
		cache = "（清单来自旧缓存，不是当前上游状态）"
	}
	algo := ""
	if p.DigestAlgo == "md5" {
		algo = "（MD5）"
	}
	return fmt.Sprintf("%s %s %s：上游 %s 的 %s（%s，官方摘要%s %s…）→ %s%s",
		verb, p.ID, p.Version, p.Tag, p.Asset, HumanBytes(p.Bytes), algo, short(p.SHA256), p.To, cache)
}

// Latest 返回这一家上游当前可装的最新版（归墟口径）。
func (h *Host) Latest(s spec.Spec) (string, bool, error) {
	cs, err := h.candidates(s, "")
	if err != nil {
		return "", false, err
	}
	return cs.list[0].Version, cs.fromCache, nil
}

// candidateSet 是带"是否降级自缓存"标记的候选集。
type candidateSet struct {
	list      []artifact.Candidate
	fromCache bool
}

func (c candidateSet) Len() int { return len(c.list) }

// officialDigest 按这一家的摘要档取官方校验值。
//
// 默认只认 SHA-256（红线：无摘要不装）。声明了 MD5OnlyDigest 的
// **压缩包装**家例外：官网清单只发 MD5，按官方 MD5 入围——下载时照校
// 官方值，落账记实测 SHA-256（见 artifact.VerifyAsset）。
// bareExe 家不适用：单文件形态官方摘要就是文件本身，弱一档等于没闸。
func officialDigest(s spec.Spec, a artifact.Asset) (string, error) {
	if s.Quirks.MD5OnlyDigest && strings.ToLower(s.Asset.Kind) != "bareexe" &&
		artifact.DigestAlgo(a.Digest) == "md5" {
		return artifact.ParseMD5(a.Digest)
	}
	return artifact.AssetDigest(a)
}

// candidatesOf 取可装发布；未指定版本时按 rankCandidates 排序。
// 指定版本按归一后的标签匹配，并保留匹配发布的拒因。
func (h *Host) candidatesOf(s spec.Spec, version string) (candidateSet, error) {
	if err := installSpecOK(s); err != nil {
		return candidateSet{}, err
	}
	if h.Art == nil {
		return candidateSet{}, fmt.Errorf("取数客户端没配（Host.Art 为空）")
	}
	selection, preferred, err := variantSpec(s, h.Variant, preferredHostedPattern(s))
	if err != nil {
		return candidateSet{}, err
	}
	rel, fromCache, err := h.sourceReleases(s)
	if err != nil {
		return candidateSet{}, err
	}
	want := NormalizeVersion(version)
	out := candidateSet{fromCache: fromCache}
	var have []string
	var rejected error
	for _, r := range rel {
		v := NormalizeVersion(r.TagName)
		match := want != "" && v == want
		// 入围只看两条闸：**草稿不装**、**没有匹配资产或没有官方摘要不装**。
		// 预发布版不再由 spec 的 Update.Channels 挡下 —— 上游既然给出了带官方摘要、
		// 形态也支持的包，机主就该能点名装它（实测 keyviz 只有 v2.0.0a3 这档预发布
		// 带 windows 便携 ZIP，通道闸一挡，这家就只剩"全部不可装"）。
		// "谁算最新"是排序那一步的事，见 rankCandidates。
		if r.Draft {
			if match && rejected == nil {
				rejected = fmt.Errorf("版本 %s 是草稿，不能安装", r.TagName)
			}
			continue
		}
		a, err := pickHosted(selection, r, preferred)
		var sha string
		if err == nil {
			sha, err = officialDigest(s, a)
		}
		if err != nil {
			if match && rejected == nil {
				rejected = fmt.Errorf("版本 %s 不可安装：%w", r.TagName, err)
			}
			continue
		}
		if want != "" && !match {
			have = append(have, v)
			continue
		}
		out.list = append(out.list, artifact.Candidate{Tag: r.TagName, Version: v,
			Pre: r.Prerelease, Asset: a, SHA256: sha})
	}
	if want != "" {
		if len(out.list) != 0 {
			return out, nil
		}
		if rejected != nil {
			return candidateSet{}, rejected
		}
		if len(have) == 0 {
			return candidateSet{}, fmt.Errorf("上游没有版本 %s（没有可装的版本）", want)
		}
		return candidateSet{}, fmt.Errorf("上游没有版本 %s（可装的：%s）", want, strings.Join(have, ", "))
	}
	if len(out.list) == 0 {
		return candidateSet{}, fmt.Errorf(
			"上游 %s/%s 的发布里没有一档能满足匹配式 %q **且带官方摘要**的资产 —— "+
				"归墟无摘要不装（这不是网络问题，是完整性闸）",
			s.Source.Owner, s.Source.Name, s.Asset.Pattern)
	}
	out.list = rankCandidates(out.list)
	return out, nil
}

func (c candidateSet) err(what string) error { return fmt.Errorf("%s：候选集为空", what) }

// rankCandidates 把候选排成**正式版在前、预发布版在后**，两段内部各按版本降序。
//
// 入围不再看通道（预发布版有可安装包就该能装），但"这一家的最新"不能因为
// 上游发了个更高的 beta 就跳过去：实测 openidea 的 nightly 版本号高于
// 0.1.58 正式版，keyviz 的 v2.0.0a3 是它唯一带便携 ZIP 的一档。前者要留在正式版
// 后面，后者要能当上第一（这家压根没有可装的正式版）。
func rankCandidates(in []artifact.Candidate) []artifact.Candidate {
	var stable, pre []artifact.Candidate
	for _, c := range in {
		if c.Pre {
			pre = append(pre, c)
		} else {
			stable = append(stable, c)
		}
	}
	return append(sortCandidatesDesc(stable), sortCandidatesDesc(pre)...)
}

// sortCandidatesDesc 按版本数值从大到小排（版本号比较走版本位）。
func sortCandidatesDesc(in []artifact.Candidate) []artifact.Candidate {
	out := append([]artifact.Candidate(nil), in...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0; j-- {
			c, err := CompareVersions(out[j].Version, out[j-1].Version)
			if err != nil {
				// 版本号认不出（实测 keyviz 的 2.0.0a3 这类字母后缀没有分隔符）
				// 不等于不用排序：退回字典序，至少让上游新发的排在前面。
				c = strings.Compare(out[j].Version, out[j-1].Version)
			}
			if c <= 0 {
				break
			}
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// candidates 内部小工具：拿第一条候选。
func (h *Host) candidates(s spec.Spec, version string) (candidateSet, error) {
	cs, err := h.candidatesOf(s, version)
	if err != nil {
		return cs, err
	}
	if cs.Len() == 0 {
		return cs, cs.err("取候选")
	}
	return cs, nil
}

// Plan 算出装机计划（**一个字节都不写盘**，只读上游清单）。
func (h *Host) Plan(s spec.Spec, version string) (*InstallPlan, error) {
	cs, err := h.candidates(s, version)
	if err != nil {
		return nil, err
	}
	c := cs.list[0]
	if !s.Update.RequireOfficialDigest && c.SHA256 == "" {
		return nil, artifact.ErrNoDigest
	}
	return &InstallPlan{
		ID: s.ID, Version: NormalizeVersion(c.Version), Tag: c.Tag,
		Asset: c.Asset.Name, URL: c.Asset.URL, SHA256: c.SHA256,
		DigestAlgo: artifact.DigestAlgo(c.Asset.Digest),
		Bytes:      c.Asset.Size, To: dataroot.VersionDirIn(h.OwnRoot, s.ID, NormalizeVersion(c.Version)),
		FromCache: cs.fromCache,
	}, nil
}

// Install 走完五道闸并把包落进归墟自己的家。
//
// dryRun=true 时只返回计划（与 Plan 同一份算法）。
// version 传空串表示"装上游最新"。
func (h *Host) Install(s spec.Spec, version string, dryRun bool) (*InstallPlan, error) {
	if h.SwitchVariant && (h.Variant == "" || NormalizeVersion(version) == "") {
		return nil, errors.New("切换安装包需要明确的版本号和安装包")
	}
	if h.SwitchVariant && s.Asset.DotNetDesktopPattern == "" {
		return nil, errors.New("此软件不支持切换安装包")
	}
	plan, err := h.Plan(s, version)
	if err != nil {
		return nil, err
	}
	if dryRun {
		return plan, nil
	}
	err = ledger.WithOwnWrite(h.OwnRoot, func(book *ledger.OwnLedger) error {
		return h.place(s, plan, book)
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}

func (h *Host) place(s spec.Spec, plan *InstallPlan, book *ledger.OwnLedger) (err error) {
	var previous ledger.TakeoverRecord
	if h.SwitchVariant {
		previous, err = variantReceipt(s, plan, book)
	} else {
		// 未记账的半态通常就地回收；程序有随行数据的家先由机主核对。
		err = checkExisting(s, plan, book)
	}
	if err != nil {
		return err
	}
	// 崩溃/断电让上一单的临时落位成了孤儿：写锁在手，它们必是死单遗骸，
	// 回收掉再开工，同 id+版本重入不留 `.tmp-` 残骸（红线 B2）。
	if err := reclaimStagingResidue(filepath.Dir(plan.To)); err != nil {
		return err
	}

	staging, finish, err := dataroot.BeginStaging(plan.To)
	if err != nil {
		return err
	}
	defer finish(&err)

	// 闸 ①②③：取数 + 官方摘要校验 + 尺寸双核
	kind := strings.ToLower(s.Asset.Kind)
	bare := kind == "bareexe"
	anchor := filepath.Join(staging, s.Layout.Anchor)
	download := anchor
	if !bare || h.KeepZip {
		if err := os.MkdirAll(h.cacheDir(), 0o755); err != nil {
			return err
		}
		if err := plainDirs(h.cacheDir()); err != nil {
			return err
		}
		// 上一单崩在中途会在缓存留下 `.download-*` 孤儿，先回收再开新临时件。
		if err := h.reclaimDownloadResidue(); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(h.cacheDir(), ".download-*")
		if err != nil {
			return err
		}
		download = tmp.Name()
		defer os.Remove(download)
		if err := tmp.Close(); err != nil {
			return err
		}
	}
	ctx := h.DownloadContext
	if ctx == nil {
		ctx = context.Background()
	}
	// 摘要闸按官方摘要的算法走：默认 SHA-256 一条路；弱摘要特例家按官方
	// MD5 校验、同时把实测 SHA-256 带回去落账（见 officialDigest）。
	var got *artifact.Fetched
	if plan.DigestAlgo == "md5" {
		got, err = h.Art.VerifyAsset(ctx, plan.asset(), download, h.OnDownload)
	} else {
		got, err = h.Art.FetchContext(ctx, plan.asset(), plan.SHA256, download, h.OnDownload)
	}
	if err != nil {
		return fmt.Errorf("取数没过闸（没落位）: %w", err)
	}
	// 双核：拿回来的摘要必须与计划里的**完全一致**（Fetch 内部已经判过，
	// 这里再判一次是防"将来谁改了 Fetch 却忘了这里"——两处的依据都是上游官方摘要）
	if plan.DigestAlgo == "md5" {
		if !strings.EqualFold(got.MD5, plan.SHA256) {
			return fmt.Errorf("落位中止：下载摘要 %s… 与计划摘要 %s… 不符",
				short(got.MD5), short(plan.SHA256))
		}
		plan.MeasuredSHA256 = got.SHA256 // 官方只给了 MD5：账本记实测 SHA-256
	} else if !strings.EqualFold(got.SHA256, plan.SHA256) {
		return fmt.Errorf("落位中止：下载摘要 %s… 与计划摘要 %s… 不符",
			short(got.SHA256), short(plan.SHA256))
	}
	plan.Bytes = got.Bytes

	switch kind {
	case "bareexe":
		if h.KeepZip {
			if err := CopyFile(download, anchor); err != nil {
				return err
			}
		}
	default:
		switch strings.ToLower(filepath.Ext(plan.Asset)) {
		case ".msi":
			// MSI 资产走系统 msiexec 的**管理安装**解出载荷再复核（见 extractMsiImage）。
			// 按实际选中的资产扩展名分支，不是按 spec 的 kind——msi 家的 legacy 便携
			// ZIP（如 keyviz 2.0.0a3）照样按 ZIP 解，不会把 zip 喂给 msiexec。
			if err := extractMsiImage(ctx, download, staging); err != nil {
				return fmt.Errorf("MSI 解包被拒（没落位）: %w", err)
			}
		case ".rar":
			// 官方 RAR 用系统 bsdtar 解出（见 extractRarImage）；包内主程序常带版本号
			// 命名，归一为锚点定名后才能过复核与启动（见 canonicalVersionedAnchor）。
			if err := extractRarImage(ctx, download, staging); err != nil {
				return fmt.Errorf("RAR 解包被拒（没落位）: %w", err)
			}
			if err := canonicalVersionedAnchor(staging, s.Layout.Anchor); err != nil {
				return fmt.Errorf("主程序归一失败（没落位）: %w", err)
			}
		default:
			if _, err := unpack.Zip(download, staging, unpack.DefaultLimits); err != nil {
				return fmt.Errorf("解包被拒（没落位）: %w", err)
			}
			if !s.Layout.AnchorAtRoot {
				if _, err := unpack.PromoteWrapper(staging); err != nil {
					return fmt.Errorf("整理解包结构失败: %w", err)
				}
			}
		}
	}
	// ZIP 的单层包装已上提；按最终托管目录检查锚点和全部必需文件。
	s.Layout.AnchorAtRoot = true
	plan.ExeRel, err = AnchorPath(staging, s)
	if err != nil {
		return fmt.Errorf("落位复核失败: %w", err)
	}
	exeSHA, herr := artifact.HashFile(filepath.Join(staging, plan.ExeRel))
	if herr != nil {
		return fmt.Errorf("算主程序自哈希失败: %w", herr)
	}
	if bare && !strings.EqualFold(exeSHA, plan.SHA256) {
		return fmt.Errorf("%w：落位单文件与官方摘要不一致", artifact.ErrDigestMismatch)
	}
	files, bytes, serr := CountTree(staging)
	if serr != nil {
		return serr
	}
	if files == 0 {
		return fmt.Errorf("解出来一个文件都没有 —— 不算装上")
	}
	if h.KeepZip {
		target := filepath.Join(h.cacheDir(), plan.Asset)
		if err := pathinfo.MoveNew(download, target); err != nil {
			// Reinstall may reuse identical bytes, but never replace another asset.
			fi, statErr := os.Lstat(target)
			if !os.IsExist(err) || statErr != nil || !fi.Mode().IsRegular() || !pathinfo.Plain(fi) {
				return fmt.Errorf("保留下载资产 %s 失败: %w", target, err)
			}
			digest, hashErr := artifact.HashFile(target)
			if hashErr != nil {
				return hashErr
			}
			// 这里比的是缓存里那份包**实测的 SHA-256**：弱摘要家的 plan.SHA256
			// 是官方 MD5，不能混比——用它自己的实测值（place 下载后已回填）。
			want := plan.SHA256
			if plan.MeasuredSHA256 != "" {
				want = plan.MeasuredSHA256
			}
			if !strings.EqualFold(digest, want) {
				return fmt.Errorf("缓存中已有同名但摘要不同的文件，未覆盖：%s", target)
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	receipt := ledger.TakeoverRecord{
		Kind: ledger.KindFetch, Tag: plan.Tag, Asset: plan.Asset, URL: plan.URL,
		ZipSHA256: plan.BookSHA256(), ExeSHA256: exeSHA, UpstreamDigest: plan.UpstreamDigest(),
		Files: files, Bytes: bytes, At: h.now().Format(time.RFC3339),
	}
	if s.Quirks.SharedProfile != "" {
		dir := filepath.Dir(filepath.Join(staging, plan.ExeRel))
		path := filepath.Join(dir, s.Quirks.SharedProfile)
		kind, err := inspectSharedProfile(path, "")
		if err != nil {
			return err
		}
		if kind == profileLocal {
			return fmt.Errorf("安装包不应包含用户资料：%s", s.Quirks.SharedProfile)
		}
		if err := prepareSharedProfile(h.OwnRoot, book, s, dir); err != nil {
			return err
		}
	}
	if h.SwitchVariant {
		err = replaceVariant(h.OwnRoot, plan, book, previous, receipt, staging)
	} else {
		err = book.CommitPlacement(h.OwnRoot, plan.ID, plan.Version, staging, receipt)
	}
	if err != nil {
		return err
	}
	plan.Files = files
	plan.ExeSHA256 = exeSHA
	// Bytes 保持"**上游包的字节数**"（计划行要说的是"下多大"）；
	// 落位后的体量另走 HostedBytes，印在"落位"那一行 —— 两个数不许混着报，
	// 否则"1.04 MiB 的包"会被读成"落位 1.04 MiB"（实测解包后是 1.97 MiB）。
	plan.HostedBytes = bytes
	plan.Done = true
	return nil
}

// extractMsiImage 用系统 msiexec 的**管理安装**（/a）把 MSI 载荷解进托管目录：
// /a 只展开文件树（WiX 惯例落在 TARGETDIR\PFiles\<产品名>\）并留一份管理映像，
// **不是装系统**——不写产品注册表、不建快捷方式、不跑自定义动作、不启服务；
// 解出的树整体上提为落位根，映像副产品（根下的 .msi/.cab 等）全部随临时目录回收。
// msiexec 不可用或解不出载荷一律如实失败——宁可拒装，不落半态（红线 B2）。
func extractMsiImage(ctx context.Context, msiPath, staging string) error {
	abs, err := filepath.Abs(msiPath)
	if err != nil {
		return err
	}
	img := filepath.Join(staging, ".msi-image")
	if err := os.MkdirAll(img, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(img)
	if out, err := exec.CommandContext(ctx, "msiexec.exe", "/a", abs, "TARGETDIR="+img, "/qn").CombinedOutput(); err != nil {
		return fmt.Errorf("msiexec /a：%w（%s）", err, strings.TrimSpace(string(out)))
	}
	src := msiImageRoot(img)
	if src == "" {
		return errors.New("管理安装没解出载荷树")
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return errors.New("管理安装解出的载荷树是空的")
	}
	for _, e := range entries {
		if e.Name() == "" || e.Name() == "." || e.Name() == ".." {
			return fmt.Errorf("管理安装解出不安全的条目名：%q", e.Name())
		}
		if err := pathinfo.MoveNew(filepath.Join(src, e.Name()), filepath.Join(staging, e.Name())); err != nil {
			return fmt.Errorf("上提载荷 %s 失败：%w", e.Name(), err)
		}
	}
	return nil
}

// msiImageRoot 定位载荷根：优先 PFiles 下唯一子目录（WiX 标准形状），
// 退而取映像根下唯一目录（只有一份 PFiles 本身时）。歧义形状交回上层判死。
func msiImageRoot(img string) string {
	if dirs := onlySubdirs(filepath.Join(img, "PFiles")); len(dirs) == 1 {
		return dirs[0]
	}
	if dirs := onlySubdirs(img); len(dirs) == 1 {
		return dirs[0]
	}
	return ""
}

func onlySubdirs(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// extractRarImage 用 Windows 自带的 bsdtar（System32\tar.exe，只读支持 RAR）把
// 官方 RAR 解进托管目录。**必须走 SystemRoot 的绝对路径**——Git Bash/MSYS 的
// PATH 里挡着 GNU tar，它读不了 RAR（实测报 "does not look like a tar archive"）。
// bsdtar 默认拒绝绝对路径与 .. 越界条目；解包失败（加密、坏块、非 RAR）如实报错，
// 交回上层不落半态（红线 B2）。
func extractRarImage(ctx context.Context, rarPath, staging string) error {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	tarExe := filepath.Join(root, "System32", "tar.exe")
	if _, err := os.Stat(tarExe); err != nil {
		return fmt.Errorf("系统 bsdtar 不可用：%w", err)
	}
	abs, err := filepath.Abs(rarPath)
	if err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, tarExe, "-xf", abs, "-C", staging).CombinedOutput(); err != nil {
		return fmt.Errorf("bsdtar -xf：%w（%s）", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// canonicalVersionedAnchor 处理"包内主程序带版本号命名"的家常便饭（HEU 的 RAR 里
// 是 <锚点去后缀>_v65.0.1.exe）：锚点原名不在根目录时，找**唯一**一个
// "<主干>+版本串+.exe"（版本串只许 v/数字/点/下划线/短横，且以 v 或数字开头）
// 改名为锚点定名。零个、多个、或中段是别的东西（README.exe）一律拒绝——宁缺勿猜。
func canonicalVersionedAnchor(staging, anchor string) error {
	if _, err := os.Stat(filepath.Join(staging, anchor)); err == nil {
		return nil
	}
	stem := strings.TrimSuffix(anchor, ".exe")
	if stem == "" || stem == anchor {
		return fmt.Errorf("锚点 %q 不是 <名>.exe，无法做版本名归一", anchor)
	}
	var found []string
	ents, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if len(name) <= len(stem)+4 || !strings.EqualFold(name[:len(stem)], stem) ||
			!strings.EqualFold(filepath.Ext(name), ".exe") {
			continue
		}
		mid := strings.Trim(name[len(stem):len(name)-len(filepath.Ext(name))], "_ -.")
		if !isVersionGloss(mid) {
			continue
		}
		found = append(found, name)
	}
	switch len(found) {
	case 1:
		return os.Rename(filepath.Join(staging, found[0]), filepath.Join(staging, anchor))
	case 0:
		return fmt.Errorf("根目录没有锚点 %q，也没有唯一可归一的版本名主程序", anchor)
	default:
		return fmt.Errorf("多个候选版本名主程序（%s），无法定夺", strings.Join(found, "、"))
	}
}

// isVersionGloss 判"这是不是版本号尾巴"：以 v 或数字开头，其余只许版本安全字符。
func isVersionGloss(s string) bool {
	if s == "" {
		return false
	}
	if !strings.EqualFold(s[:1], "v") && (s[0] < '0' || s[0] > '9') {
		return false
	}
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= '0' && r <= '9', r == 'v', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

// checkExisting 看这一版是不是已经在位：账上登记过的，同摘要报"已有"、异摘要报漂移。
//
// **落位未记账的半态**（盘上有目录、账上没登记 = 改名之后写账之前被打断）
// 不算装：账是唯一事实源，这块目录无从复核采信（包已删，摘要对不回字节），
// 就地回收，随后同 id+版本 干净重跑整条链（红线 B2"记账与落位要么都成要么都不算装"）。
func checkExisting(s spec.Spec, plan *InstallPlan, book *ledger.OwnLedger) error {
	if _, err := os.Lstat(plan.To); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("无法复核既有落位 %s：%w", plan.To, err)
	}
	if e := book.Entries[plan.ID]; e != nil && slices.Contains(e.Versions, plan.Version) {
		if rec, ok := e.Takeovers[plan.Version]; ok && rec.ZipSHA256 != "" && !receiptMatches(rec, plan) {
			return &DigestDriftError{ID: plan.ID, Version: plan.Version,
				Book: bookDigestForDisplay(rec, plan), Upstream: plan.SHA256}
		}
		return &AlreadyThereError{Path: plan.To}
	}
	if s.Quirks.SharedProfile != "" {
		if err := checkUnrecordedProfile(plan.To, s, book); err != nil {
			return err
		}
	}
	if s.Quirks.PreserveVersionData {
		return fmt.Errorf("发现未登记的落位 %s，可能含随行数据；请先核对并移走，不会自动覆盖", plan.To)
	}
	return reclaimUnplaced(plan.To)
}

// reclaimUnplaced 删掉一个账上未登记的版本落位目录（中断留下的脏落位）。
// 只碰普通目录（链接/重解析点一律拒删），删不干净就地报错 ——
// 宁可这一单失败，也不带着半态往下走；这不算"清干净了"，算"没装成，还得人看"。
func reclaimUnplaced(dir string) error {
	if err := plainDirs(dir); err != nil {
		return fmt.Errorf("未记账的落位目录不合规矩，拒绝自动回收：%w", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("回收未记账的落位目录 %s 失败：%w", dir, err)
	}
	return nil
}

// reclaimStagingResidue 清掉软件目录下的 `.tmp-` 中间态残骸（下完未解包/
// 解包未落位就崩的现场）。账本写锁在手，还躺着的只可能来自死进程；
// 与卸载残骸 `.removing-` 不同，这类目录没有任何"等人核对"的凭据价值，
// 回收是恢复幂等的正解。拒删不合规矩的条目，删除失败如实报错。
func reclaimStagingResidue(parent string) error {
	items, err := os.ReadDir(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // 这家还没开过张，自然没有残骸
	}
	if err != nil {
		return err
	}
	for _, it := range items {
		if !it.IsDir() || !strings.Contains(it.Name(), dataroot.TmpInfix) {
			continue
		}
		stale := filepath.Join(parent, it.Name())
		if err := plainDirs(stale); err != nil {
			return fmt.Errorf("临时落位残骸 %s 不合规矩，拒绝自动清理：%w", stale, err)
		}
		if err := os.RemoveAll(stale); err != nil {
			return fmt.Errorf("清理中断留下的临时落位 %s 失败：%w", stale, err)
		}
	}
	return nil
}

// reclaimDownloadResidue 回收中断下载留在缓存里的 `.download-*` 孤儿临时件
// （defer 只救得回还能跑清理的进程，崩溃救不回）。只删普通文件：名字像但形状
// 不对的条目不是这条链造的，宁可不碰，也不越界删人的东西。
func (h *Host) reclaimDownloadResidue() error {
	dir := h.cacheDir()
	items, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, it := range items {
		if !strings.HasPrefix(it.Name(), ".download-") {
			continue // KeepZip 保留的正式资产与别的缓存一概不碰
		}
		path := filepath.Join(dir, it.Name())
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || !pathinfo.Plain(fi) {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("清理中断留下的下载临时件 %s 失败：%w", path, err)
		}
	}
	return nil
}

// receiptMatches 判"这次上游的包还是不是账上记的那一份"。
//
// 默认家直接比 64 位官方摘要；弱摘要特例家账本里 ZipSHA256 存的是**下载时
// 实测**的 SHA-256（装机前无从预测），上游有没有换包只能比 UpstreamDigest
// 里那枚官方 MD5——官方值一变就是"包变了"，报漂移而不是静默重装。
func receiptMatches(rec ledger.TakeoverRecord, plan *InstallPlan) bool {
	if plan.DigestAlgo == "md5" {
		return strings.EqualFold(rec.UpstreamDigest, "md5:"+plan.SHA256)
	}
	return strings.EqualFold(rec.ZipSHA256, plan.SHA256)
}

// bookDigestForDisplay 把漂移报错里的"账上那枚"换成与上游同算法的值，
// 两边摆出来才对得上口径（弱摘要家比的是 MD5，不是实测 SHA-256）。
func bookDigestForDisplay(rec ledger.TakeoverRecord, plan *InstallPlan) string {
	if plan.DigestAlgo == "md5" {
		return strings.TrimPrefix(rec.UpstreamDigest, "md5:")
	}
	return rec.ZipSHA256
}

// asset 回填一个只带下载信息的 Asset（Fetch 只要 URL/Size/Name）。
func (p *InstallPlan) asset() artifact.Asset {
	algo := p.DigestAlgo
	if algo == "" {
		algo = "sha256"
	}
	return artifact.Asset{Name: p.Asset, Size: p.Bytes, URL: p.URL,
		Digest: algo + ":" + p.SHA256}
}

// BookSHA256 是进账本的 64 位包摘要：默认家 = 官方摘要（下载即逐字节核过）；
// 弱摘要特例家 = 下载时实测的 SHA-256（官方值另存 UpstreamDigest）。
func (p *InstallPlan) BookSHA256() string {
	if p.MeasuredSHA256 != "" {
		return p.MeasuredSHA256
	}
	return p.SHA256
}

// UpstreamDigest 返回落账用的官方摘要原文（带算法前缀）；默认家留空
// （它们的官方摘要就是 ZipSHA256 本身，无需重复登记）。
func (p *InstallPlan) UpstreamDigest() string {
	if p.DigestAlgo == "" || p.DigestAlgo == "sha256" {
		return ""
	}
	return p.DigestAlgo + ":" + p.SHA256
}

// HostSlot 让"装"位走**自己托管**这条链（默认路径）。
//
// 找不到上游候选时报带原因的普通错误（"候选集为空"一类），不假成功。
type HostSlot struct{ H *Host }

// Install 实现 Installer：从上游取数装到归墟自己家（version 传空 = 装最新）。
func (o HostSlot) Install(id string, version string) error {
	s, ok := spec.Get(id)
	if !ok {
		return fmt.Errorf("装机失败：%s 没有登记 spec，没有来源与匹配式就无从取数", id)
	}
	_, err := o.H.Install(s, version, false)
	return err
}

// InstallSlot 返回"装"位的实现（自己托管）。
func InstallSlot() Installer { return HostSlot{H: DefaultHost()} }
