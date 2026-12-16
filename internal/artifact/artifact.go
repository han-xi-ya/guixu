// Package artifact 是归墟**自己**的上游走数与完整性校验层。
//
// # 为什么必须有这一层
//
// "装软件"只有一条路：归墟自己从上游取数、自己校验、自己解包、自己落位。
// **运行时不许依赖任何外部工具箱**（判据 legacy-free-runtime 机械卡死这条）。
//
// 实现口径参考了旧家工程的实证（同为 Go 的取数/版本管理代码踩过坑）：
// **只借结论，不引代码、不读它的数据根** ——
// 例如"无官方摘要不入围"、"裸 exe 不能当产物"、"主址之外要有镜像但镜像必须
// 过同一道摘要闸"，这三条都是它们用真机事故换来的，不必我们再撞一遍。
//
// 本包只管两件事：**拿到清单**与**拿到可信的字节**。
// 挑哪一版、落哪儿、记什么账，是引擎（internal/engine）的事，不在这里。
//
// # 校验的信任根在哪（实测取证 2026-12-08 18:5x）
//
// GitHub Releases API 的每个资产自带 `digest` 字段，形如 `sha256:<hex>`：
//
//	airsnip-v1.1.2-win-x64.zip   size=1,089,282  digest=sha256:83b66aa8…85e78272
//	airsnip-v1.1.2-win-x64.exe   size=1,997,824  digest=sha256:ba94f767…d7866023
//	latest.json                  size=513        digest=sha256:81a4b1a9…0e40423d
//
// ⇒ 摘要是**上游在 API 响应里给的**，不是我们自己算完自己认。
// 这条区别决定了"无摘要必须拒装"能成立：我们比对的是第三方可信声明。
//
// # 为什么镜像是安全的（以及为什么允许）
//
// 直连 GitHub 在国内网络下时通时断。镜像回退**不降低安全性**，因为
// 下载回来的字节必须与 API 里那份 `digest` 逐字节相符 ——
// 摘要对了就是对的包，谁传的无所谓；摘要不对就地删除并报错。
// 前提：**镜像只用于取资产字节，绝不用于取清单与摘要**（清单只走 api.github.com，
// 否则就是让不可信源同时给出答案和判卷标准）。
package artifact

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrNoDigest 表示上游没给官方摘要。
//
// 单独一个哨兵：调用方要能判出"这家不是坏了，是**没有可信声明可用**"，
// 据此拒装而不是重试（红线：无摘要不装）。
var ErrNoDigest = errors.New("上游未提供官方摘要，拒绝无校验安装")

// ErrDigestMismatch 表示下回来的字节与官方摘要不符。
//
// 命中这一条**必须就地删除落盘文件**并报错 —— 留着一个"摘要不符的包"在缓存里，
// 下一次很容易被人当成"再试一次就成了"（红线 B2 同族：不留中间态）。
var ErrDigestMismatch = errors.New("下载内容与官方摘要不符")

// APIBase 是清单与摘要的**唯一**来源。
const APIBase = "https://api.github.com"

// Asset 是 Release 上的一个可下载文件。
type Asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Digest 是官方摘要，形如 "sha256:<hex>"。
	Digest string `json:"digest"`
	// URL 是直连下载地址。
	URL string `json:"browser_download_url"`
}

// Release 是一条上游发布。
type Release struct {
	TagName    string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Published  string  `json:"published_at"`
	Assets     []Asset `json:"assets"`
}

// Client 取上游清单与资产字节。
type Client struct {
	// APIBaseURL 留空走 APIBase；测试里指向 httptest 服务。
	APIBaseURL string
	// PreviewBases are read-only fallbacks. Never used for installation.
	PreviewBases []string
	// Mirrors 是**只作用于资产下载**的加速前缀（空串表示直连）。
	//
	// 顺序即优先级；每条都是一个前缀，拼在原始 URL 前面（实测形制：
	// `https://ghfast.top/https://github.com/.../file.zip`）。
	Mirrors []string
	// HTTPClient 可注入（测试用）；留空用下面的默认超时。
	HTTPClient *http.Client
	// ListTimeout / FetchTimeout 两段超时：清单要快失败，下载要给足时间。
	ListTimeout  time.Duration
	FetchTimeout time.Duration
	// UserAgent 送出去（GitHub API 要求带 UA，不带会被 403）。
	UserAgent string
	// CacheTTL 是清单缓存时长。
	//
	// 为什么要缓存：未认证 API 每小时只有 60 次配额（实测），而界面每次刷新、
	// 每次查更新都要读清单。旧实现同处踩过并加了缓存（remote.go 的 releaseCache）。
	// TTL 内复用同一仓库的清单；请求失败时允许降级，但必须标记为旧数据（红线 E1）。
	CacheTTL time.Duration
	// Token 是 GitHub 访问令牌（来源：环境变量 GITHUB_TOKEN，装配层注入）。
	//
	// 带 token 的配额是 5000 次/小时（匿名只有 60），这是撞限流问题的正解。
	// 红线两条：**只在 official=true 的请求（api.github.com 路径）上附带**，
	// 镜像/预览基址永远拿不到它；且它是密钥 —— 不落盘、不进缓存文件、不进日志。
	Token string
	// CacheFile 是清单缓存的落盘路径（口径：<root>/cache/releases.json，由 dataroot 给出）。
	//
	// 为什么落盘：内存缓存在重启即失效 —— 每次开机都要把全部仓库重拉一遍，
	// 匿名配额 60 次/小时根本不够 23 家托管用。落盘的只有清单行、ETag 与
	// 取数时刻（都是公开数据 + 不敏感的校验器），**绝不含 token**。
	// 空串 = 只用内存（测试里零值 Client 的默认行为不变）。
	CacheFile string

	listMu      sync.Mutex
	listCache   map[[2]string]cachedReleases
	cacheLoaded bool
}

type cachedReleases struct {
	rows []Release
	at   time.Time
	// etag 是上游 200 响应里的校验器，供 If-None-Match 条件请求用。
	// 304 不消耗配额 —— 重复刷新撞限流的主要止血点。
	etag string
}

// New 造一个默认客户端（直连 + 常见加速镜像兜底）。
func New() *Client {
	return &Client{
		PreviewBases: []string{"https://ghfast.top/https://api.github.com", "https://gh-proxy.com/https://api.github.com", "https://ghproxy.net/https://api.github.com"},
		Mirrors:      []string{"", "https://ghfast.top/", "https://gh-proxy.com/"},
		ListTimeout:  10 * time.Second,
		FetchTimeout: 5 * time.Minute,
		UserAgent:    "guixu-host",
		CacheTTL:     10 * time.Minute,
		// token 只从环境变量来（密钥红线：不写进 prefs.json 明文落盘）。
		Token: strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
	}
}

func (c *Client) apiBase() string {
	if c.APIBaseURL != "" {
		return strings.TrimRight(c.APIBaseURL, "/")
	}
	return APIBase
}

func (c *Client) ua() string {
	if c.UserAgent != "" {
		return c.UserAgent
	}
	return "guixu-host"
}

func (c *Client) httpClient(defaultTimeout time.Duration) *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Transport: artifactTransport, Timeout: defaultTimeout}
}

// Releases 列某家上游的全部发布（含资产与官方摘要），带 TTL 缓存。
//
// 第二个返回值 `fromCache` 表示这次给的是**旧缓存**（网络失败时降级）——
// 调用方必须把它显示出来：拿十分钟前的清单当"当前上游状态"是谎报（红线 E1）。
//
// **清单只走 APIBase，不走镜像**（见包注释）：与 旧实现的做法不同 ——
// 它把 API 也走加速镜像，那等于让不可信源同时给出答案和判卷标准。
// 归墟这里镜像只搬运字节，摘要一律以 api.github.com 的响应为准。
func (c *Client) Releases(owner, repo string) (rel []Release, fromCache bool, err error) {
	rows, at, err := c.releaseSnapshot(owner, repo, false)
	if err != nil && !at.IsZero() && len(rows) > 0 {
		return rows, true, nil
	}
	return rows, false, err
}

// RefreshReleases checks the official API even within the normal cache TTL.
// A cached ETag still rides along as If-None-Match, so an unchanged upstream
// answers 304 and costs zero quota. A nonzero timestamp on failure identifies
// the last official snapshot.
func (c *Client) RefreshReleases(owner, repo string) ([]Release, time.Time, error) {
	return c.releaseSnapshot(owner, repo, true)
}

func (c *Client) releaseSnapshot(owner, repo string, refresh bool) ([]Release, time.Time, error) {
	key := [2]string{strings.ToLower(owner), strings.ToLower(repo)}
	c.listMu.Lock()
	c.loadDiskCacheLocked()
	cached := c.listCache[key]
	c.listMu.Unlock()
	if !refresh && !cached.at.IsZero() && c.CacheTTL > 0 && time.Since(cached.at) < c.CacheTTL {
		return cached.rows, cached.at, nil
	}

	live, etag, notMod, err := c.fetchReleasesCond(owner, repo, cached.etag)
	if err != nil {
		return cached.rows, cached.at, err
	}
	at := time.Now()
	if notMod {
		// 304：上游确认清单没变 —— 复用缓存行并刷新时间戳。
		// 这不是"拿旧数据冒充当前"：刚刚有官方服务器盖过章。
		live, etag = cached.rows, cached.etag
	}
	c.listMu.Lock()
	if c.listCache == nil {
		c.listCache = make(map[[2]string]cachedReleases)
	}
	c.listCache[key] = cachedReleases{rows: live, etag: etag, at: at}
	c.persistDiskCacheLocked()
	c.listMu.Unlock()
	return live, at, nil
}

// fetchReleasesCond 是一次真实取数（只走 api.github.com，条件请求带上缓存 ETag）。
func (c *Client) fetchReleasesCond(owner, repo, etag string) ([]Release, string, bool, error) {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return nil, "", false, fmt.Errorf("取数需要 owner 与 repo，得到 %q/%q", owner, repo)
	}
	return c.releasePage(c.apiBase(), owner, repo, etag, true)
}

// releasePage 拉一页清单。
//
// official 是红线的闸：token 与 If-None-Match **只加在给官方 API 的请求上**
// （official=true，即 api.github.com 路径，测试里是其替身）；
// 镜像/预览基址（PreviewBases）匿名取数，永远见不到 token 与缓存校验器。
func (c *Client) releasePage(base, owner, repo, etag string, official bool) ([]Release, string, bool, error) {
	url := fmt.Sprintf("%s/repos/%s/%s/releases?per_page=60", base, owner, repo)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "", false, err
	}
	req.Header.Set("User-Agent", c.ua())
	req.Header.Set("Accept", "application/vnd.github+json")
	if official {
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
	}

	to := c.ListTimeout
	if to == 0 {
		to = 30 * time.Second
	}
	cl := c.httpClient(to)
	resp, err := cl.Do(req)
	if err != nil {
		return nil, "", false, releaseConnectionError(err)
	}
	defer resp.Body.Close()
	if official && etag != "" && resp.StatusCode == http.StatusNotModified {
		return nil, etag, true, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", false, releaseStatusError(resp, string(body), official && c.Token == "")
	}
	var rel []Release
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, "", false, fmt.Errorf("上游清单不是合法 json（%s/%s）：%w", owner, repo, err)
	}
	return rel, strings.TrimSpace(resp.Header.Get("ETag")), false, nil
}

// --- 磁盘清单缓存（重启不再冷启动全重拉） ---

// diskReleasesCache 是清单缓存的落盘格式。
// 落盘的只有清单行、ETag、取数时刻 —— 没有 token（密钥红线），
// 而且即便文件被别的程序改掉，可信性判定仍只发生在下载时的摘要比对上。
type diskReleasesCache struct {
	Version int                         `json:"version"`
	Entries map[string]diskReleaseEntry `json:"entries"`
}

type diskReleaseEntry struct {
	Rows []Release `json:"rows"`
	ETag string    `json:"etag,omitempty"`
	At   time.Time `json:"at"`
}

const diskReleasesCacheVersion = 1

// loadDiskCacheLocked 首次访问时把磁盘清单缓存并进内存（只此一次）。
// 文件缺失/损坏/版本不符 ⇒ 当作没有 —— 缓存是加速件不是台账，不许因它报错。
func (c *Client) loadDiskCacheLocked() {
	if c.cacheLoaded {
		return
	}
	c.cacheLoaded = true
	if c.CacheFile == "" {
		return
	}
	raw, err := os.ReadFile(c.CacheFile)
	if err != nil {
		return
	}
	var f diskReleasesCache
	if json.Unmarshal(raw, &f) != nil || f.Version != diskReleasesCacheVersion {
		return
	}
	if c.listCache == nil {
		c.listCache = make(map[[2]string]cachedReleases, len(f.Entries))
	}
	for k, e := range f.Entries {
		owner, repo, ok := strings.Cut(k, "/")
		if !ok || e.At.IsZero() || strings.ToLower(owner) != owner || strings.ToLower(repo) != repo {
			continue
		}
		key := [2]string{owner, repo}
		if _, live := c.listCache[key]; live {
			continue // 内存里的更新，不覆盖
		}
		c.listCache[key] = cachedReleases{rows: e.Rows, etag: e.ETag, at: e.At}
	}
}

// persistDiskCacheLocked 原子回写（临时文件 + rename，不留半截 json）。
func (c *Client) persistDiskCacheLocked() {
	if c.CacheFile == "" {
		return
	}
	f := diskReleasesCache{Version: diskReleasesCacheVersion, Entries: make(map[string]diskReleaseEntry, len(c.listCache))}
	for k, v := range c.listCache {
		f.Entries[k[0]+"/"+k[1]] = diskReleaseEntry{Rows: v.rows, ETag: v.etag, At: v.at}
	}
	b, err := json.Marshal(&f)
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(c.CacheFile), 0o700) != nil {
		return
	}
	tmp := c.CacheFile + ".tmp"
	if os.WriteFile(tmp, b, 0o600) != nil {
		return
	}
	_ = os.Rename(tmp, c.CacheFile)
}

// ParseDigest 剥 `sha256:` 前缀并校验十六进制长度。
//
// 只认 sha256：将来上游换算法要显式扩这里，**不许"看起来像摘要就当摘要"**。
func ParseDigest(raw string) (hexStr string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ErrNoDigest
	}
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return "", fmt.Errorf("%w（摘要字段没有算法前缀：%q）", ErrNoDigest, raw)
	}
	algo, hexStr := strings.ToLower(s[:i]), strings.ToLower(s[i+1:])
	if algo != "sha256" {
		return "", fmt.Errorf("只认 sha256 官方摘要，遇到 %s", algo)
	}
	if len(hexStr) != sha256.Size*2 {
		return "", fmt.Errorf("sha256 摘要长度应为 %d 个十六进制字符，实际 %d：%q",
			sha256.Size*2, len(hexStr), hexStr)
	}
	if _, derr := hex.DecodeString(hexStr); derr != nil {
		return "", fmt.Errorf("摘要不是十六进制：%w", derr)
	}
	return hexStr, nil
}

// AssetDigest 取某个资产的官方摘要（已剥前缀）。
//
// 没有或格式不对 ⇒ ErrNoDigest 链，调用方据此拒装。
func AssetDigest(a Asset) (string, error) { return ParseDigest(a.Digest) }

// DigestAlgo 返回摘要字段的算法前缀（小写）；空串 = 没有可识别的前缀。
func DigestAlgo(raw string) string {
	s := strings.TrimSpace(raw)
	i := strings.IndexByte(s, ':')
	if i < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(s[:i]))
}

// ParseMD5 剥 `md5:` 前缀并校验十六进制长度。
//
// 只服务 MD5OnlyDigest 特例家（见 spec.Quirks）：官方清单只发 MD5 时用它取
// 校验值。**它不顶替 ParseDigest 的默认闸**——落账与 install-receipt 认的
// 仍是下载时实测出来的 SHA-256。
func ParseMD5(raw string) (string, error) {
	if DigestAlgo(raw) != "md5" {
		return "", fmt.Errorf("不是 md5 摘要：%q", raw)
	}
	hexStr := strings.ToLower(strings.TrimSpace(raw[strings.IndexByte(raw, ':')+1:]))
	if len(hexStr) != md5.Size*2 {
		return "", fmt.Errorf("md5 摘要长度应为 %d 个十六进制字符，实际 %d：%q", md5.Size*2, len(hexStr), hexStr)
	}
	if _, err := hex.DecodeString(hexStr); err != nil {
		return "", fmt.Errorf("摘要不是十六进制：%w", err)
	}
	return hexStr, nil
}

// Pick 从一批资产里按匹配式与类型挑一个。
//
// 为什么要挑：实测同一条 Release 并挂着**裸 exe（上游自更新用）+ zip（便携包）+
// latest.json（更新清单）**三种资产。挑错一个就有两种坏结果：
// 把裸 exe 当产物（那不是可解包的"包"），或把清单文件当软件。
// 匹配式（如 `airsnip-*-win-x64.zip`）就是这条闸。
func Pick(assets []Asset, pattern string) (Asset, error) {
	if strings.TrimSpace(pattern) == "" {
		return Asset{}, fmt.Errorf("没给资产匹配式，无从挑包")
	}
	var tried []string
	for _, a := range assets {
		tried = append(tried, a.Name)
		ok, err := match(pattern, a.Name)
		if err != nil {
			return Asset{}, err
		}
		if ok {
			if strings.TrimSpace(a.URL) == "" {
				return Asset{}, fmt.Errorf("资产 %s 没有下载地址", a.Name)
			}
			return a, nil
		}
	}
	return Asset{}, fmt.Errorf("这条发布里没有匹配 %q 的资产（实有：%s）",
		pattern, strings.Join(tried, ", "))
}

// match 做受限 glob 匹配（`*` 与字面字符），大小写不敏感。
//
// 自己写而不用 filepath.Match 的原因：Match 在 Windows 上把 `\` 当路径分隔、
// 且资产名是纯文本匹配，只需要 `*` —— 写死它最省事也最好测（红线 F2 同族：
// 判据要按目标的真实约定来，不是按库的默认行为）。
//
// 算法是经典双指针回溯：`*` 记下位置，匹配失败就让它多吃一个字符再试。
// （第一版用"逐段 Index"的写法，两个 `*` 就连环误判 —— 被自己的测试抓住了。）
func match(pattern, name string) (bool, error) {
	p := strings.ToLower(strings.TrimSpace(pattern))
	n := strings.ToLower(name)
	pi, ni := 0, 0
	star, mark := -1, 0
	for ni < len(n) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star = pi
			mark = ni
			pi++
		case pi < len(p) && p[pi] == n[ni]:
			pi++
			ni++
		case star >= 0:
			// 回溯：让上一个 `*` 多吞一个字符
			pi = star + 1
			mark++
			ni = mark
		default:
			return false, nil
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p), nil
}

// Match 导出版（引擎与判据共用一份匹配口径）。
func Match(pattern, name string) (bool, error) { return match(pattern, name) }

// PickFor 按匹配式挑资产，**两级召回**。
//
// 为什么不能只按匹配式判一次（旧实现的实证坑，remote.go 的 findPortableAsset）：
// 上游改过名 —— 早期版本的资产前缀是项目原名，现行前缀是改名后的；
// 只用现名前缀精确匹配，**历史版本会整列消失**，机主想回退就没得选。
// 于是兜底一级：名称里含目标版本号、且扩展名与"匹配式的字面后缀段"一致，就算命中。
//
// 这套规则**全从数据推出来**（匹配式 + 版本号），代码里没有任何软件名 ——
// 差异面只在 internal/spec（判据钉着）。
func PickFor(assets []Asset, pattern, version string) (Asset, error) {
	if strings.TrimSpace(pattern) == "" {
		return Asset{}, fmt.Errorf("没给资产匹配式，无从挑包")
	}
	// 第一级：按匹配式精确命中
	for _, a := range assets {
		ok, err := match(pattern, a.Name)
		if err != nil {
			return Asset{}, err
		}
		if ok && strings.TrimSpace(a.URL) != "" {
			return a, nil
		}
	}
	// 第二级：兜底召回 —— 用匹配式推出来的"后缀段 + 扩展名"，不写死任何名字
	suffix, ext := patternTail(pattern)
	norm := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(version)), "v")
	var tried []string
	for _, a := range assets {
		tried = append(tried, a.Name)
		lower := strings.ToLower(a.Name)
		if norm == "" || suffix == "" {
			continue
		}
		if strings.HasSuffix(lower, ext) && strings.HasSuffix(lower, suffix) &&
			strings.Contains(lower, norm) && strings.TrimSpace(a.URL) != "" {
			return a, nil
		}
	}
	return Asset{}, fmt.Errorf("这条发布里没有匹配 %q 的资产（版本 %s；实有：%s）",
		pattern, version, strings.Join(tried, ", "))
}

// patternTail 从匹配式里推出"必须成立的字面后缀"与扩展名。
//
// `foo-*-win-x64.zip` → ("-win-x64.zip", ".zip")；
// `*.zip` → (".zip", ".zip")（没有中段约束，只认扩展名）。
func patternTail(pattern string) (suffix, ext string) {
	p := strings.ToLower(strings.TrimSpace(pattern))
	ext = filepath.Ext(p)
	if i := strings.LastIndexByte(p, '*'); i >= 0 {
		return p[i+1:], ext
	}
	return p, ext
}

// Candidate 是一条"可装"的候选：版本 + 资产 + 官方摘要。
//
// 摘要在这里就必须带上 —— 判据 install-receipt 要求账里每条落位都有可信摘要，
// 没有摘要的 release 在这一层就被剔掉，不会流到下载那一步。
type Candidate struct {
	Tag     string
	Version string // 剥掉前导 v 的 tag（归一口径由版本位负责，这里只做机械剥离）
	Pre     bool
	Asset   Asset
	SHA256  string
}

// Candidates 过滤出"可装"的发布。
//
// 四条剔除规则（与 旧实现的列表闸同结论，各自独立成立）：
//  1. draft 不入围（防御性，未认证 API 本就不返）；
//  2. 预发布版默认不入围（`allowPre` 由 spec.Update.Channels 决定 —— 数据说话）；
//  3. 没有匹配资产的 release 不入围（裸 exe 不算产物：那是上游自更新用的"待解压包"）；
//  4. **没有官方摘要的不入围**：完整性校验不能缺位，缺摘要就地拒（ErrNoDigest）。
func Candidates(releases []Release, pattern string, allowPre bool) []Candidate {
	var out []Candidate
	for _, r := range releases {
		if r.Draft {
			continue
		}
		if r.Prerelease && !allowPre {
			continue
		}
		a, err := PickFor(r.Assets, pattern, r.TagName)
		if err != nil {
			continue
		}
		sha, derr := AssetDigest(a)
		if derr != nil {
			continue // 没摘要的 release 压根不进候选（不是"下回来再说"）
		}
		out = append(out, Candidate{
			Tag: r.TagName, Version: strings.TrimPrefix(r.TagName, "v"),
			Pre: r.Prerelease, Asset: a, SHA256: sha,
		})
	}
	return out
}

// Fetched 是一次可信下载的结果。
type Fetched struct {
	Path   string
	Bytes  int64
	SHA256 string
	// MD5 只在 VerifyAsset 路径里有值：按资产的官方 MD5 校验时的实收值。
	MD5 string
}

// VerifyAsset 下载资产并按**资产自带的官方摘要**校验（sha256 或 md5 皆认）。
//
// 与 FetchContext 的分工：那条是默认闸（只认 SHA-256，GitHub/selfupdate/
// 归档链都走它，一个字节行为不变）；这条供 engine 的 MD5OnlyDigest 特例家
// 用（spec.Quirks 实证位）——官网清单只发 MD5 时按官方 MD5 校验，
// 同时返回**实测的 SHA-256** 给落账与后续复核用。
//
// 算法选择只看摘要前缀，不看调用方拼的参数：md5 摘要若被当成 sha256 的
// 十六进制喂给 FetchContext，32≠64 直接报错，不会演成"比对通过"。
func (c *Client) VerifyAsset(ctx context.Context, a Asset, dst string,
	onProgress func(done, total int64)) (*Fetched, error) {
	switch algo := DigestAlgo(a.Digest); algo {
	case "sha256":
		hexStr, err := ParseDigest(a.Digest)
		if err != nil {
			return nil, err
		}
		return c.FetchContext(ctx, a, hexStr, dst, onProgress)
	case "md5":
		want, err := ParseMD5(a.Digest)
		if err != nil {
			return nil, err
		}
		return c.fetchVerifyMD5(ctx, a, want, dst, onProgress)
	default:
		if strings.TrimSpace(a.Digest) == "" {
			return nil, ErrNoDigest
		}
		return nil, fmt.Errorf("不支持的官方摘要算法 %q", algo)
	}
}

// fetchVerifyMD5 边下边算 MD5 与 SHA-256：前者对官方值，后者落账。
// 三道闸与 FetchContext 同构（摘要不符删半成品、尺寸双核、落盘复量），
// 镜像逐条过同一道 MD5 闸。
func (c *Client) fetchVerifyMD5(ctx context.Context, a Asset, wantHex, dst string,
	onProgress func(done, total int64)) (*Fetched, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(wantHex) == "" {
		return nil, ErrNoDigest
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, fmt.Errorf("建下载目录失败: %w", err)
	}
	mirrors := c.Mirrors
	if len(mirrors) == 0 {
		mirrors = []string{""}
	}
	var errs []error
	for _, m := range mirrors {
		if onProgress != nil {
			onProgress(0, a.Size)
		}
		got, err := c.fetchOneMD5(ctx, m+a.URL, a, wantHex, dst, onProgress)
		if err == nil {
			return got, nil
		}
		_ = os.Remove(dst)
		if errors.Is(err, context.Canceled) {
			return nil, err
		}
		errs = append(errs, fmt.Errorf("%s：%w", m, err))
	}
	return nil, fmt.Errorf("下载并校验 %s 失败（试过 %d 个源）：%w",
		a.Name, len(mirrors), errors.Join(errs...))
}

func (c *Client) fetchOneMD5(ctx context.Context, url string, a Asset, wantHex, dst string,
	onProgress func(done, total int64)) (*Fetched, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	to := c.FetchTimeout
	if to == 0 {
		to = 5 * time.Minute
	}
	cl := c.httpClient(to)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua())
	resp, err := cl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回 %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return nil, err
	}
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	sha, sum := sha256.New(), md5.New()
	total := a.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	limit := int64(-1)
	if a.Size > 0 {
		limit = a.Size + 1
	}
	var src io.Reader = resp.Body
	if limit > 0 {
		src = io.LimitReader(resp.Body, limit)
	}
	var written int64
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if werr := func() error {
				wn, werr2 := f.Write(buf[:n])
				written += int64(wn)
				if werr2 != nil {
					return werr2
				}
				_, _ = sha.Write(buf[:wn])
				_, _ = sum.Write(buf[:wn])
				if onProgress != nil {
					onProgress(written, total)
				}
				return nil
			}(); werr != nil {
				return nil, fmt.Errorf("下载中断：%w", werr)
			}
			if int64(n) < int64(len(buf)) && limit > 0 && written >= limit {
				break
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return nil, fmt.Errorf("下载中断：%w", rerr)
		}
	}
	ferr := f.Close()
	f = nil
	if ferr != nil {
		return nil, fmt.Errorf("写盘失败：%w", ferr)
	}
	if a.Size > 0 && written > a.Size {
		return nil, fmt.Errorf("实收字节超过上游声明的 %d —— 断流，不装", a.Size)
	}
	gotMD5 := hex.EncodeToString(sum.Sum(nil))
	if !strings.EqualFold(gotMD5, wantHex) {
		return nil, fmt.Errorf("%w：官方 %s，实收 %s", ErrDigestMismatch, wantHex, gotMD5)
	}
	if a.Size > 0 && written != a.Size {
		return nil, fmt.Errorf("字节数与上游声明不符：声明 %d，实收 %d", a.Size, written)
	}
	st, serr := os.Stat(dst)
	if serr != nil {
		return nil, serr
	}
	if st.Size() != written {
		return nil, fmt.Errorf("落盘大小与写入字节不符：盘上 %d，写入 %d", st.Size(), written)
	}
	return &Fetched{Path: dst, Bytes: written,
		SHA256: hex.EncodeToString(sha.Sum(nil)), MD5: gotMD5}, nil
}

// Fetch 下载资产到 dst，并**边下边算 sha256**，与官方摘要逐字节比对。
//
// 三道闸，少一道都出过事：
//  1. 摘要比对（不合规 ⇒ 删文件 + ErrDigestMismatch）；
//  2. 声明尺寸比对（Content-Length 与实收不符 ⇒ 报错，不返回半成品）；
//  3. 落盘后再读一次大小（写失败/磁盘满不能被当成成功）。
//
// 镜像按 Mirrors 顺序试；**每条镜像都必须过同一道摘要闸**。
func (c *Client) Fetch(a Asset, wantHex string, dst string) (*Fetched, error) {
	return c.FetchContext(context.Background(), a, wantHex, dst, nil)
}

// FetchContext 是 Fetch 的可取消版，并可选上报**字节级进度**。
//
// 为什么要单独一层（而不是在 Fetch 里塞个全局回调）：
//   - 取消必须是**下载中段真能停**，不是"下完了再看一眼要不要取消"；
//     任务层（`engine.Hub`）只有拿到 ctx 才能给出"已请求取消：等当前这一段收手"
//     这种真话，否则取消回执就是谎报（红线 A5）。
//   - 进度只有真下过才准报：`onProgress` 为 nil 时**一次都不调**，
//     上层据此画"不确定条"而不是编一个百分比（旧实现纪律：没有进度事件源就登记缺口）。
func (c *Client) FetchContext(ctx context.Context, a Asset, wantHex string, dst string,
	onProgress func(done, total int64)) (*Fetched, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(wantHex) == "" {
		return nil, ErrNoDigest
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return nil, fmt.Errorf("建下载目录失败: %w", err)
	}
	mirrors := c.Mirrors
	if len(mirrors) == 0 {
		mirrors = []string{""}
	}
	var errs []error
	for _, m := range mirrors {
		if onProgress != nil {
			onProgress(0, a.Size)
		}
		url := m + a.URL
		got, err := c.fetchOneCtx(ctx, url, a, wantHex, dst, onProgress)
		if err == nil {
			return got, nil
		}
		// 任何一次失败都要保证没留下半成品
		_ = os.Remove(dst)
		if errors.Is(err, context.Canceled) {
			// 取消不是"某个源坏了"，直接停：换源重试等于替机主把已经按下的取消吞掉
			return nil, err
		}
		// 摘要不符换源再试是可以的（可能这条镜像坏了），但**错误链必须留着** ——
		// 上层要能 errors.Is 出 ErrDigestMismatch，把"被换过的包"与"网断了"分开说。
		errs = append(errs, fmt.Errorf("%s：%w", m, err))
	}
	return nil, fmt.Errorf("下载并校验 %s 失败（试过 %d 个源）：%w",
		a.Name, len(mirrors), errors.Join(errs...))
}

func (c *Client) fetchOneCtx(ctx context.Context, url string, a Asset, wantHex string, dst string,
	onProgress func(done, total int64)) (*Fetched, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	to := c.FetchTimeout
	if to == 0 {
		to = 5 * time.Minute
	}
	cl := c.httpClient(to)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.ua())
	resp, err := cl.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回 %d", resp.StatusCode)
	}

	f, err := os.Create(dst)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	// **实收字节也设上限**：声明 Size 与 MaxBytes 对齐，多读 1 字节即断流。
	// 只做事后比对是不够的 —— 上游（或某个镜像）真吐出一个超大的流时，
	// 我们要在写满盘之前停下来，而不是下完才发现不对（旧实现同处口径：MaxBytes）。
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()
	total := a.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	limit := int64(-1)
	if a.Size > 0 {
		limit = a.Size + 1
	}
	var src io.Reader = resp.Body
	if limit > 0 {
		src = io.LimitReader(resp.Body, limit)
	}
	// 拷贝走"分块 + 每块上报"，这样取消能在**下载中段**真停下来，
	// 而不是等整个包下完才回头看一眼要不要取消。
	var written int64
	buf := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if werr := func() error {
				wn, werr2 := f.Write(buf[:n])
				written += int64(wn)
				if werr2 != nil {
					return werr2
				}
				_, _ = hash.Write(buf[:wn])
				if onProgress != nil {
					onProgress(written, total)
				}
				return nil
			}(); werr != nil {
				return nil, fmt.Errorf("下载中断：%w", werr)
			}
			if int64(n) < int64(len(buf)) && limit > 0 && written >= limit {
				break
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return nil, fmt.Errorf("下载中断：%w", rerr)
		}
	}
	ferr := f.Close()
	f = nil
	if ferr != nil {
		return nil, fmt.Errorf("写盘失败：%w", ferr)
	}
	if a.Size > 0 && written > a.Size {
		return nil, fmt.Errorf("实收字节超过上游声明的 %d —— 断流，不装", a.Size)
	}

	got := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(got, wantHex) {
		return nil, fmt.Errorf("%w：官方 %s，实收 %s", ErrDigestMismatch, wantHex, got)
	}
	if a.Size > 0 && written != a.Size {
		return nil, fmt.Errorf("字节数与上游声明不符：声明 %d，实收 %d", a.Size, written)
	}
	st, serr := os.Stat(dst)
	if serr != nil {
		return nil, serr
	}
	if st.Size() != written {
		return nil, fmt.Errorf("落盘大小与写入字节不符：盘上 %d，写入 %d", st.Size(), written)
	}
	return &Fetched{Path: dst, Bytes: written, SHA256: got}, nil
}

// HashFile 算一个已落盘文件的 sha256（解包后主程序自哈希用）。
//
// 注意口径：这是**我们自己算的**，用来日后核对"文件有没有被上游自更新覆盖掉"
// （airsnip 的怪癖会原地覆盖托管 exe）；它**不是**装前的校验依据 ——
// 装前只认上游给的 `digest`（否则就是自己出题自己判卷）。
func HashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
