package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 本文件是**远端版本面**：把上游每条发布逐条摊开，并标出它在归墟这边的状态。
//
// # 为什么要有这一层（机主 2026-12-08 19:5x 的点名）
//
// 「看不到 airsnip 远端其他版本列表」——数据其实一直在（`artifact.Candidates`），
// 但 Candidates 的语义是"**可装的候选**"：draft、无摘要、没有匹配资产的发布
// 都被它**静默丢掉**了。丢掉对装机是对的，对"给机主看上游有什么"是错的：
// 少一条却不说是为什么少，等于把"上游没有"演成"我没找到"。
//
// 所以这一层反过来做：**每条发布都出一行**，出局的原因写进 `BlockedNote`
// （旧实现同条纪律：MODULES.md §6.7 第 9 条「出局必须带拒因，不是静默少一条」）。
//
// # 这一层同时是将来版本表的**唯一数据源**
//
// 界面不许自己拼 URL、不许自己判摘要档、不许自己格式化数字 ——
// 那些都在这一层做完（数值格式化只在后端一处）。

// RemoteRow 是远端版本表的一行。
type RemoteRow struct {
	// Version 是归一后的版本号（剥前导 v，用于比较与排序）。
	Version string
	// Tag 是上游原样标签 —— **照显不剥 v**（旧实现口径：`state.slint` 的 VersionRow.tag）。
	Tag string
	// Pre 是预发布标记（来自上游 prerelease 字段，不由 UI 解析后缀）。
	Pre bool
	// SizeBytes / SizeText 是上游包的大小（实测字节数与人话档）。
	SizeBytes int64
	SizeText  string
	// Published 是发布日期（ISO 前 10 位，**不换算时区、不做相对时间**——旧实现口径）。
	Published string
	// DigestHex 是官方摘要（剥掉算法前缀）；空 = 上游没给。
	DigestHex string
	// DigestText 是可信度档：官方摘要 / 无摘要。
	DigestText string
	// Asset 是选中的资产名（没有可装资产时是这条发布里最像的那个文件名）。
	Asset            string
	Packages         []spec.PackageChoice
	InstalledPackage string
	// ArchText / FormText 是架构与包形态档（从资产名推，不写死任何软件名）。
	ArchText string
	FormText string
	// ReleaseURL 是这一版的 Release 页（逐版本外链，旧实现有、归墟以前没有）。
	ReleaseURL string
	// Installed / Active / Running 是这一版在归墟这边的状态（以现场为准）。
	Installed bool
	Active    bool
	Running   bool
	// BlockedNote 是"为什么不能装"；空串 = 可装。
	BlockedNote string

	// —— 以下为切片 3 的本机实况面（只加字段与取数，不动上面任何一档语义）——

	// UptimeText 是这一版**此刻在跑**的已运行时长档（"4 小时 58 分"）。
	// 不在跑、或启动时刻读不到 → 留空（留空 ≠ "0 分钟"，也不 = 没跑）。
	UptimeText string
	// InstallSizeBytes / InstallSizeText 是归墟自己落位里**这一版**实测的体积与
	// 文件数（三档：约 / 至少 / 未统计完）。这一版没落位 → 留空。
	InstallSizeBytes int64
	InstallSizeText  string
	// DataDirText 是这一家数据改道位（spec.Process.DataRelocate 展开 %APPDATA% 后）
	// 的实测档："存在 · 约 2.0 MB · 12 个文件"；取不到（含不存在）写"未知"，
	// **不许演成"没有数据"**。spec 没声明改道 → 留空（界面整件不实例化）。
	DataDirText string
}

// Installable 报告这一版能不能直接装。
func (r RemoteRow) Installable() bool { return r.BlockedNote == "" }

// StateText 是状态列的人话（四档：已安装 / 当前生效 / 可安装 / 不可装）。
func (r RemoteRow) StateText() string {
	switch {
	case r.BlockedNote != "":
		return "不可装"
	case r.Active:
		return "当前生效"
	case r.Installed:
		return "已安装"
	default:
		return "可安装"
	}
}

// RemoteList 是远端版本面的结果。
type RemoteList struct {
	ID        string
	Source    string // 上游仓库地址（出错时要让人能自己去核）
	Rows      []RemoteRow
	FromCache bool   // 清单来自旧缓存（上游此刻连不上）
	FetchedAt string // 这次取数的时间（界面上要能说"这是什么时候看的"）
	Err       string // 取数失败的原因（**失败 ≠ 没有版本**，两档永不互混）
	Notice    string // 清单降级或确实为空时的说明及恢复动作
}

// archRe / formRe 从资产名里推架构与形态（纯模式，不含任何软件名）。
var (
	archRe = regexp.MustCompile(`(?i)(win-)?(x64|x86_?64|amd64|arm64|aarch64|x86|i686|i386)`)
	extRe  = regexp.MustCompile(`(?i)\.(zip|exe|msi|msix|rar|rar5|7z|tar|gz|AppImage|deb|dmg)$`)
)

// ListRemote 列出这一家上游的全部发布，并标出归墟这边的状态。
//
// 排序：版本降序（数值比较，不是字典序 —— 实测 0.9.3 与 0.14.0 会排反）。
// 另外**补一行"本机有、上游没有"的版本**（旧实现同口径：`host_view.rs:129-148`），
// 那行的上游列全空，`BlockedNote` 说明它不来自上游。
func (h *Host) ListRemote(s spec.Spec) (*RemoteList, error) {
	out := &RemoteList{ID: s.ID, Source: fmt.Sprintf("https://github.com/%s/%s", s.Source.Owner, s.Source.Name)}
	if s.Source.Kind == "Site" {
		out.Source = s.Source.FeedURL
	}
	if h.Art == nil {
		return nil, fmt.Errorf("取数通道没配（Host.Art 为空）")
	}
	now := h.now()
	at := now
	var rel []artifact.Release
	var err error
	if s.Source.Kind == "Github" {
		rel, at, err = h.Art.RefreshReleases(s.Source.Owner, s.Source.Name)
		if err != nil && !at.IsZero() {
			out.FromCache = true
			out.Notice = "仅供查看：当前显示旧缓存。" + err.Error()
			err = nil
		}
	} else {
		rel, _, err = h.sourceReleases(s)
	}
	previewSource := ""
	if err != nil && s.Source.Kind == "Github" && len(h.Art.PreviewBases) != 0 {
		var fallbackErr error
		rel, previewSource, fallbackErr = h.Art.PreviewReleases(s.Source.Owner, s.Source.Name)
		if fallbackErr != nil {
			err = fmt.Errorf("%w；备用清单：%v", err, fallbackErr)
		} else {
			out.Notice = "仅供查看：当前显示只读镜像，官方源恢复后请刷新。" + err.Error()
			at = now
			err = nil
			out.Source += "（只读镜像：" + previewSource + "）"
		}
	}
	if err != nil {
		// 失败要**带原因返回**，不许回一个空列表让上层演成"上游没有版本"
		out.Err = err.Error()
		return out, nil
	}
	out.FetchedAt = at.Format("2006-01-02 15:04:05")
	if len(rel) == 0 && out.Notice == "" {
		out.Notice = "上游没有任何版本记录，请查看官方发布页，待发布后刷新。"
	}

	// 归墟这边的现场（哪些版已落位、哪个生效、有没有在跑）
	installed := map[string]bool{}
	active := ""
	led, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		return nil, err
	}
	if e, ok := led.Entries[s.ID]; ok {
		for _, v := range e.Versions {
			installed[v] = true
		}
		active = e.ActiveVersion
	}

	// 数据目录是**每家一个**的实况（与版本无关），量一次全行共用。
	dataDir := dataDirText(s, h.OwnRoot)

	specErr := installSpecOK(s)
	preferred := preferredHostedPattern(s)
	seen := map[string]bool{}
	for _, r := range rel {
		norm := NormalizeVersion(r.TagName)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		row := RemoteRow{
			Version: norm, Tag: r.TagName, Pre: r.Prerelease,
			Published: cutDate(r.Published),
		}
		if out := s.Source; out.Kind != "" && out.Owner != "" {
			row.ReleaseURL = fmt.Sprintf("https://github.com/%s/%s/releases/tag/%s", out.Owner, out.Name, r.TagName)
		}
		if s.Source.Kind == "Site" {
			row.ReleaseURL = s.Source.FeedURL
		}
		var a artifact.Asset
		var perr error
		if specErr != nil {
			// 不支持落位的形态仍展示严格匹配的上游资产和官方摘要。
			a, perr = artifact.Pick(r.Assets, s.Asset.Pattern)
		} else {
			a, perr = pickHosted(s, r, preferred)
		}
		if perr != nil {
			if msi, ok := perr.(msiAlternative); ok {
				row.Asset, row.FormText, row.ArchText = msi.name, formOf(msi.name), archOf(msi.name)
			} else {
				row.Asset, row.FormText, row.ArchText = describeAssets(r.Assets, s.Asset.Pattern)
			}
			row.BlockedNote = perr.Error()
			if len(r.Assets) > 0 && row.Asset == "" {
				row.Asset = r.Assets[0].Name
			}
		} else {
			row.Asset = a.Name
			row.SizeBytes = a.Size
			row.SizeText = HumanBytes(a.Size)
			row.FormText = formOf(a.Name)
			row.ArchText = archOf(a.Name)
			if d, derr := officialDigest(s, a); derr != nil {
				row.BlockedNote = fmt.Sprintf("%s 没有可用的 SHA-256 官方摘要，不能自动安装", a.Name)
				if strings.HasPrefix(a.Digest, "md5:") {
					row.BlockedNote = "官方仅提供 MD5；自动安装要求 SHA-256，可手动核验后导入。"
				}
			} else {
				row.DigestHex = d
				row.DigestText = "官方摘要"
				if strings.HasPrefix(a.Digest, "md5:") {
					// 这家登记了"官网只发 MD5"特例位（spec.Quirks.MD5OnlyDigest）：
					// 按官方 MD5 校验下载，可信度如实标弱一档，不演成 SHA-256 档。
					row.DigestText = "官方摘要（MD5）"
				}
			}
			if r.Draft {
				row.BlockedNote = "上游标为草稿（draft）"
			}
		}
		if specErr != nil {
			row.BlockedNote = specErr.Error()
			if strings.EqualFold(s.Asset.Kind, "nsis") {
				row.FormText = "NSIS 安装包"
			}
		}
		if previewSource != "" || out.FromCache {
			row.BlockedNote = out.Notice
		}
		row.Installed = installed[norm]
		row.Active = active != "" && norm == active
		if row.Installed {
			row.InstallSizeBytes, row.InstallSizeText = installSize(h.OwnRoot, s.ID, norm)
		}
		if s.Asset.DotNetDesktopPattern != "" {
			var receipt ledger.TakeoverRecord
			if e := led.Entries[s.ID]; e != nil {
				receipt = e.Takeovers[norm]
			}
			row.InstalledPackage = installedPackageLabel(s, norm, receipt.Asset)
			if specErr == nil && !r.Draft && previewSource == "" && !out.FromCache {
				row.Packages = hostedPackageChoices(s, r, preferred, row.Installed, receipt)
			}
		}
		row.DataDirText = dataDir
		out.Rows = append(out.Rows, row)
	}

	// 本机有、上游没有的版：补行（旧实现口径），并说明它不是从上游来的
	for v := range installed {
		if seen[v] {
			continue
		}
		extra := RemoteRow{
			Version: v, Tag: v, Installed: true, Active: active == v,
			DigestText: "—", ArchText: "—", FormText: "—", Published: "—",
			BlockedNote: "本机已有，上游这条发布列表里没有（迁移来的或上游删了）",
			DataDirText: dataDir,
		}
		extra.InstallSizeBytes, extra.InstallSizeText = installSize(h.OwnRoot, s.ID, v)
		out.Rows = append(out.Rows, extra)
	}

	starts := runningVersions(h.OwnRoot, s, led)
	for i := range out.Rows {
		row := &out.Rows[i]
		if since, ok := starts[row.Version]; ok {
			row.Running = true
			row.UptimeText = UptimeText(since, now)
		}
	}

	sort.SliceStable(out.Rows, func(i, j int) bool {
		c, err := CompareVersions(out.Rows[i].Version, out.Rows[j].Version)
		if err != nil {
			return out.Rows[i].Version > out.Rows[j].Version
		}
		return c > 0
	})
	return out, nil
}

// cutDate 取 ISO 时间的前 10 位（旧实现口径：不换算时区、不做相对时间）。
func cutDate(iso string) string {
	iso = strings.TrimSpace(iso)
	if len(iso) >= 10 {
		return iso[:10]
	}
	if iso == "" {
		return "—"
	}
	return iso
}

// formOf 从资产名推包形态档。
func formOf(name string) string {
	m := extRe.FindStringSubmatch(name)
	if m == nil {
		return "未知形态"
	}
	switch strings.ToLower(m[1]) {
	case "zip":
		return "便携 zip"
	case "exe":
		return "裸 exe"
	case "msi":
		return "msi 安装包"
	case "msix":
		return "msix 包渠道"
	default:
		return strings.ToLower(m[1]) + " 包"
	}
}

// archOf 从资产名推架构档（多个用顿号串，旧实现同形制）。
func archOf(name string) string {
	m := archRe.FindAllStringSubmatch(name, -1)
	if len(m) == 0 {
		return "—"
	}
	var seen []string
	for _, g := range m {
		a := strings.ToLower(g[2])
		switch a {
		case "x64", "x86_64", "amd64":
			a = "x64"
		case "arm64", "aarch64":
			a = "arm64"
		case "x86", "i686", "i386":
			a = "x86"
		}
		dup := false
		for _, s := range seen {
			if s == a {
				dup = true
			}
		}
		if !dup {
			seen = append(seen, a)
		}
	}
	return strings.Join(seen, "、")
}

// describeAssets 在"没有匹配资产"时，把这条发布实际有什么说出来
// —— 拒因要能让人自己判断，而不是只给一个"不匹配"。
//
// 代表资产取**最像能装的那一个**（见 nearestAsset），不是 API 返回的第一条：
// 实测 keyviz v2.0.0a 的第一条资产是 mac 的 dmg，照顺序取就把 mac 包演成了
// "这一版的包"，架构列还跟着报 arm64 —— 机主只会更看不懂。
func describeAssets(assets []artifact.Asset, pattern string) (asset, form, arch string) {
	if len(assets) == 0 {
		return "", "无资产", "—"
	}
	asset = nearestAsset(assets, pattern)
	return asset, "匹配 " + pattern + " 未命中", archOf(asset)
}

// nearestAsset 给"这版最接近能装的包"打分：Windows 的 > 扩展名与声明匹配式同族的 >
// 其它平台的包；同分保持上游顺序（确定性）。
func nearestAsset(assets []artifact.Asset, pattern string) string {
	wantExt := strings.ToLower(filepath.Ext(pattern))
	best, bestScore := "", -1
	for _, a := range assets {
		n := strings.ToLower(a.Name)
		score := 0
		if strings.Contains(n, "win") {
			score += 4
		}
		if wantExt != "" && filepath.Ext(n) == wantExt {
			score += 3
		}
		for _, alien := range []string{"macos", "mac", "linux", "dmg", "deb", "rpm", "appimage"} {
			if strings.Contains(n, alien) {
				score -= 3
				break
			}
		}
		if score > bestScore {
			best, bestScore = a.Name, score
		}
	}
	return best
}

// measureTree 数一个目录（或单个文件）的字节与常规文件数，并给三档话术
// —— 口径与旧管家的体积面一致：**数没数全，必须说出口**。
//
//   - 全部数到 → "约 2.0 MB"
//   - 有符号链接、管道等数不到的条目 → "至少 2.0 MB"（这是下界，不装作数全了）
//   - 中途出错（目录不存在、没权限……）→ "未统计完" + err **非空**：
//     不许把 err 折成一个 0 冒充"这一版是空壳"（红线 A2：查不到必须报错）。
func measureTree(dir string) (bytes int64, files int, say string, err error) {
	var sum int64
	var n int
	var lower bool // 见到过非常规也非目录的条目 ⇒ 结果是下界
	err = filepath.Walk(dir, func(p string, info os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		switch {
		case info.IsDir():
			// 目录本身不占口径里的"文件数"
		case info.Mode().IsRegular():
			n++
			sum += info.Size()
		default:
			lower = true
		}
		return nil
	})
	if err != nil {
		return 0, 0, "未统计完", err
	}
	if lower {
		return sum, n, "至少 " + humanSize(sum), nil
	}
	return sum, n, "约 " + humanSize(sum), nil
}

// humanSize 是"本机实况体积"的档位（约/至少 两档的前缀由调用方给）。
//
// 与 HumanBytes（上游包大小列，MiB 口径）刻意分开：这一档要跟旧管家的
// 体积话术对齐，两处口径不同是界面点名的，不是随手写岔的。
func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// installSize 量归墟自己落位里这一版的实际占位。
// 没数出来时字节给 0、话术给"未统计完" —— 屏面上不许出现一个冒充成功的数。
func installSize(root, id, version string) (bytes int64, text string) {
	b, files, say, err := measureTree(dataroot.VersionDirIn(root, id, version))
	if err != nil {
		return 0, "未统计完"
	}
	return b, fmt.Sprintf("%s · %d 个文件", say, files)
}

// dataDirText 说这一家数据目录的实况:解析出真实路径 + 体积。
//
// 只吃 spec,不硬编码软件名、不读别家路径(legacy-free-runtime)。解析优先级:
//   - Quirks.SharedProfile → <root>/data/<id>(归墟 junction 改道)
//   - Quirks.PortableProfileDir → <root>/<id>(归墟 env 改道)
//   - Process.DataRelocate → 模板展开 %VAR% 后的路径(如 airsnip、motty 的 %APPDATA%\motty)
//   - 仅 Quirks.DataRelocate 却没位置 → "未知"(没得量,不许演成"没有数据")
//   - 都没声明 → ""(界面整件不实例化)
//
// 量得到 → "<路径> · 存在 · 约X · N个文件";知道路径但读不到/没数完 → "<路径> · 未知"
// (读不到 ≠ 没数据,红线同口径)。
func dataDirText(s spec.Spec, root string) string {
	path := resolveDataDir(s, root)
	if path == "" {
		if s.Quirks.DataRelocate {
			return "未知"
		}
		return ""
	}
	_, files, say, merr := measureTree(path)
	if merr != nil {
		return path + " · 未知"
	}
	return fmt.Sprintf("%s · 存在 · %s · %d 个文件", path, say, files)
}

// resolveDataDir 按优先级算出这一家数据目录的绝对路径;无声明或解析失败返回空串。
func resolveDataDir(s spec.Spec, root string) string {
	switch {
	case s.Quirks.SharedProfile != "":
		return dataroot.FeatureDataDirIn(root, s.ID)
	case s.Quirks.PortableProfileDir:
		return filepath.Join(root, s.ID)
	case s.Process.DataRelocate != "":
		if p, err := ledger.ResolveRoot(s.Process.DataRelocate); err == nil {
			return p
		}
	}
	return ""
}

// DataDirPath 导出给装配层：返回这一家已声明数据目录的绝对路径（无声明返回空串）。
// 界面据此决定是否显示「数据目录」页签并画树（界面不自己算路径，红线单源）。
func DataDirPath(s spec.Spec, root string) string { return resolveDataDir(s, root) }
