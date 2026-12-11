package mcp

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"guixu/internal/engine"
	"guixu/internal/platform/windows/porttable"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/procguard"
	"guixu/internal/spec"
)

// tools_portkill.go 是归墟 MCP 面上唯一的破坏性工具族（二段式）：
//
//	guixu_portkill_prepare(port)  只读侦察 + 发放一次性确认 token（无杀伤力）
//	guixu_portkill_execute(token) 消费 token + 三指纹复核后才真正结束进程
//
// 双保险（都缺不了）：
//  1. 机主授权文件 <数据根>/state/mcp-access.json 里 {"<portkill>": true}
//     （键名单源 spec.FeaturePortKill；文件缺/键假/文件坏一律 fail-closed 拒
//     执行并给指引，每次调用现读盘——撤权即时生效，会话内不养缓存）；
//  2. 二段确认：token 内存态、一次性、120 秒过期，execute 对 pid+路径+
//     启动时间三指纹复核（平台层 KillVerified 句柄内还要再核一遍，双重复核）。
//
// 系统关键进程与归墟自身永久拒杀：平台 procguard.Inspect 红线（pid≤4、
// Windows 目录、csrss/wininit/services/lsass/smss/winlogon 等名单、别的会话、
// 自身）之外，通道层再补"同 exe 基名即归墟自身"一条——两闸独立于授权态。

// ---------- 授权闸（默认全关） ----------

const (
	accessFileName    = "mcp-access.json"
	accessDirName     = "state"
	maxAccessFileByte = 16 << 10 // 授权文件本应只有一小段 JSON，超限即异常，不采信
)

// portkillAllowed 现读授权文件判 portkill 键。任何异常收敛为"拒绝 + 原因"
// （fail-closed：宁可错杀，绝不带病放行）。
func portkillAllowed(root string) (bool, string) {
	path := filepath.Join(root, accessDirName, accessFileName)
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Sprintf("授权文件不存在（%s，默认全关）", path)
	}
	if err != nil {
		return false, fmt.Sprintf("授权文件不可读：%v", err)
	}
	if !fi.Mode().IsRegular() {
		return false, fmt.Sprintf("授权文件不是常规文件（%s）", path)
	}
	if fi.Size() > maxAccessFileByte {
		return false, fmt.Sprintf("授权文件超过 %d 字节上限（%d 字节），视为异常拒读", maxAccessFileByte, fi.Size())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Sprintf("授权文件读取失败：%v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var doc map[string]json.RawMessage
	if err := dec.Decode(&doc); err != nil {
		return false, fmt.Sprintf("授权文件不是合法 JSON 对象：%v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return false, "授权文件尾部有多余内容，视为损坏"
	}
	// 全键过一遍再裁决：命中键先返回会把"portkill:true + 未知键"的坏文件
	// 因 map 遍历序时而时而放行时而拒——判据不许看洗牌脸色。
	var on *bool
	for k, raw := range doc {
		if k != spec.FeaturePortKill {
			return false, fmt.Sprintf("授权文件含未知键 %q（契约外字段一律不采信）", k)
		}
		var v bool
		if err := json.Unmarshal(raw, &v); err != nil {
			return false, fmt.Sprintf("键 %q 的值不是布尔：%v", k, err)
		}
		on = &v
	}
	switch {
	case on == nil:
		return false, fmt.Sprintf("授权文件里没有 %q 键（缺键按默认关处理）", spec.FeaturePortKill)
	case !*on:
		return false, fmt.Sprintf("键 %q 未开（文件在但值为 false）", spec.FeaturePortKill)
	}
	return true, ""
}

// accessGuidance 是给模型的完整指引（两个 handler 共用的错误文案）。
func accessGuidance(root string, reason string) string {
	path := filepath.Join(root, accessDirName, accessFileName)
	return fmt.Sprintf("端口查杀未获机主授权：%s。请机主在 %s 写入 {\"%s\": true} 后重试"+
		"（授权每次调用现读，即时生效，无需重启本服务）；双保险：文件放行后仍需 "+
		"%s → %s 二段确认才能落地杀伤。",
		reason, path, spec.FeaturePortKill, toolPortkillPrepare, toolPortkillExecute)
}

// ---------- 一次性确认 token（内存态，进程生命周期即 token 生命周期） ----------

// portkillTokenTTL 是确认窗口的长度：要盖住一次真实的"模型读完占用清单 →
// 决策 → 回发 execute"往返，又要短到泄出的 token 在下一轮对话前必然失效。
const portkillTokenTTL = 120 * time.Second

// portkillMaxTokens 是在途 token 硬上限（防只 prepare 不 execute 的会话堆积）。
const portkillMaxTokens = 64

// killToken 一枚一次性查杀授权：绑定完整进程指纹（pid+路径+创建时间 ticks），
// execute 消费时必须对系统实况复查同款指纹（防 TOCTOU 杀错 / PID 复用）。
type killToken struct {
	id       string
	port     int
	pid      uint32
	path     string
	created  uint64
	issuedAt time.Time
	used     bool
}

// killTokens 发放/消费库。条目消费或过期后仍按 TTL 窗口清扫，四态归因
// （不存在/已使用/已过期/可用）供错误文案如实指认。
type killTokens struct {
	mu   sync.Mutex
	byID map[string]*killToken
	ttl  time.Duration
	now  func() time.Time
}

func newKillTokens(ttl time.Duration, now func() time.Time) *killTokens {
	if ttl <= 0 {
		ttl = portkillTokenTTL
	}
	if now == nil {
		now = time.Now
	}
	return &killTokens{byID: map[string]*killToken{}, ttl: ttl, now: now}
}

// Issue 发放一枚绑定目标指纹的 token，返回明文 ID（只出现在 prepare 回执）。
func (s *killTokens) Issue(port int, pid uint32, path string, created uint64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	if len(s.byID) >= portkillMaxTokens {
		return "", fmt.Errorf("在途确认令牌已满（%d 枚上限，过期件已自动清扫仍满），等待旧令牌过期后重新 prepare", portkillMaxTokens)
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("随机令牌生成失败：%w", err)
	}
	id := hex.EncodeToString(buf)
	s.byID[id] = &killToken{id: id, port: port, pid: pid, path: path, created: created, issuedAt: s.now()}
	return id, nil
}

// Consume 原子消费：一经尝试即置 used（此后任何失败都不返还令牌，
// "失败重试"不许变成无限重放）。返回 (令牌, 可放行, 拒绝归因)。
func (s *killTokens) Consume(id string) (*killToken, bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.byID[id]
	s.sweepLocked() // 先取引用再清扫：归因不因槽位回收而退化为"不存在"
	if !ok {
		return nil, false, "令牌不存在，或已随过期/使用后的清扫作废"
	}
	if t.used {
		return t, false, "令牌已被使用（一次性令牌不可复用，请重新 prepare 获取新令牌）"
	}
	if s.now().Sub(t.issuedAt) > s.ttl {
		delete(s.byID, id)
		return t, false, fmt.Sprintf("令牌已过期（有效期 %d 秒），请重新 prepare 获取新令牌", int(s.ttl.Seconds()))
	}
	t.used = true
	return t, true, ""
}

// sweepLocked 清两类失效条目：过期未消费（超 TTL 即删）；已消费且出审计窗
// （2×TTL 内保留，供"已使用"归因）。
func (s *killTokens) sweepLocked() {
	for id, t := range s.byID {
		age := s.now().Sub(t.issuedAt)
		if t.used {
			if age > 2*s.ttl {
				delete(s.byID, id)
			}
			continue
		}
		if age > s.ttl {
			delete(s.byID, id)
		}
	}
}

// Pending 返回在途（未消费）token 数（测试与诊断用）。
func (s *killTokens) Pending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.byID {
		if !t.used {
			n++
		}
	}
	return n
}

// ---------- 后端 seam（真装配 = porttable + procguard + procexec） ----------

// procFingerprint 一枚进程指纹：pid + 镜像路径 + 创建时间（FILETIME ticks）。
// Path/Created 为零值表示系统侧读不到（权限/已退），对应目标不可放行查杀。
type procFingerprint struct {
	PID     uint32
	Path    string
	Created uint64
	Deny    string // 非空 = 平台红线/查询失败的拒批原因（此时指纹不可信）
}

// occupantEndpoint 一条占用端点的展示事实。
type occupantEndpoint struct {
	Protocol string
	Local    string
	Remote   string
	State    string
}

// portOccupant 一个占用进程的完整档案（多端点归拢到同一 pid 名下）。
type portOccupant struct {
	Fingerprint procFingerprint
	Endpoints   []occupantEndpoint
}

// portRelease 收口端口查杀的平台原语；单测注入假件驱动全链路。
type portRelease interface {
	// Occupants 查 port 的占用进程与逐 pid 指纹（含平台红线判定）。
	Occupants(port int) ([]portOccupant, error)
	// Current 按 pid 现查当前指纹（进程已不在/开不了 → error）。
	Current(pid uint32) (procFingerprint, error)
	// Terminate 平台层带指纹复核的查杀（procexec.KillVerified）。
	Terminate(pid uint32, want procFingerprint) (procexec.Result, error)
}

// windowsRelease 是真装配：读表解析在 porttable，身份核验在 procguard，
// 复核查杀在 procexec —— syscall 全部留在平台层。
type windowsRelease struct{}

func (windowsRelease) Occupants(port int) ([]portOccupant, error) {
	eps, err := porttable.Endpoints(uint16(port))
	if err != nil {
		return nil, err
	}
	var order []uint32
	byPid := map[uint32]*portOccupant{}
	for _, ep := range eps {
		o, seen := byPid[ep.PID]
		if !seen {
			o = &portOccupant{Fingerprint: fingerprintOf(ep.PID)}
			byPid[ep.PID] = o
			order = append(order, ep.PID)
		}
		row := occupantEndpoint{Protocol: ep.Protocol, Local: ep.Local.String(), State: porttable.TCPStateName(ep.State)}
		if ep.Protocol == "TCP" && hasPeer(ep.Remote) {
			row.Remote = ep.Remote.String()
		}
		o.Endpoints = append(o.Endpoints, row)
	}
	out := make([]portOccupant, 0, len(order))
	for _, pid := range order {
		out = append(out, *byPid[pid])
	}
	return out, nil
}

func (windowsRelease) Current(pid uint32) (procFingerprint, error) {
	fp := fingerprintOf(pid)
	if fp.Deny != "" {
		return fp, errors.New(fp.Deny)
	}
	return fp, nil
}

func (windowsRelease) Terminate(pid uint32, want procFingerprint) (procexec.Result, error) {
	return procexec.KillVerified(pid, procguard.Identity{Path: want.Path, Created: want.Created}, 3*time.Second)
}

// fingerprintOf 开查询句柄核身：拿到路径+创建时间，或拿到拒批原因。
func fingerprintOf(pid uint32) procFingerprint {
	fp := procFingerprint{PID: pid}
	h, err := procguard.OpenQuery(pid)
	if err != nil {
		fp.Deny = fmt.Sprintf("打不开 PID %d 的查询句柄（已退出或权限不足）", pid)
		return fp
	}
	defer h.Close()
	id, err := h.Inspect(pid)
	fp.Path, fp.Created = id.Path, id.Created
	if err != nil {
		fp.Deny = err.Error()
	}
	return fp
}

// portkillHardDeny 通道层附加的永久拒杀（独立于一切授权态）：平台 Inspect
// 红线之外的余集——同归墟自身 exe 的其它实例（杀 GUI 等于毁掉撤闸通道本身）。
func portkillHardDeny(fp procFingerprint) string {
	if fp.PID <= 4 {
		return "PID ≤ 4 为系统核心进程（System Idle/System/Registry），永久拒杀"
	}
	if fp.Deny != "" {
		return fp.Deny
	}
	name := strings.ToLower(filepath.Base(fp.Path))
	if name == "" {
		return "读不到目标镜像路径，无从确证杀谁，拒杀"
	}
	if own, err := os.Executable(); err == nil &&
		(strings.EqualFold(filepath.Base(own), name) || strings.EqualFold(fp.Path, own)) {
		return fmt.Sprintf("目标是归墟自身（%s），MCP 通道永久拒杀", name)
	}
	return ""
}

// fileTimeText 把 FILETIME ticks（1601 起 100ns）折成 RFC3339 本地时刻。
func fileTimeText(ticks uint64) string {
	if ticks < epochFileTimeOffset {
		return ""
	}
	return time.UnixMicro(int64((ticks - epochFileTimeOffset) / 10)).Local().Format(time.RFC3339)
}

// epochFileTimeOffset 是 1601-01-01 → 1970-01-01 的 100ns  ticks 差。
const epochFileTimeOffset = 116444736000000000

// ---------- guixu_portkill_prepare（只读侦察 + 发 token，无杀伤力） ----------

// portkillPrepareHandler 组第一段处理器。授权闸先于端口查询：闸关时连表都不读，
// 模型拿不到任何"看似可用"的确认物，指引错误即完整交代。
func portkillPrepareHandler(ownRoot string, rel portRelease, tokens *killTokens) server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		root := engine.LocalProcess{OwnRoot: ownRoot}.Root()
		if ok, reason := portkillAllowed(root); !ok {
			return mcp.NewToolResultError(accessGuidance(root, reason)), nil
		}
		port, perr := req.RequireInt("port")
		if perr != nil {
			return mcp.NewToolResultError("port 参数缺失或不是整数（须为 1-65535）"), nil
		}
		if port < 1 || port > 65535 {
			return mcp.NewToolResultErrorf("端口号非法: %d（须为 1-65535 整数）", port), nil
		}
		occupants, qerr := rel.Occupants(port)
		if qerr != nil {
			return mcp.NewToolResultErrorf("端口 %d 查询失败：%v", port, qerr), nil
		}
		if len(occupants) == 0 {
			return textResult(resultPayload{
				"port": port, "count": 0, "occupants": []any{},
				"message": fmt.Sprintf("端口 %d 当前无进程占用，无需查杀", port),
			})
		}
		items := make([]resultPayload, 0, len(occupants))
		issued := 0
		for _, o := range occupants {
			row := occupantPayload(o)
			if deny := portkillHardDeny(o.Fingerprint); deny != "" {
				row["killable"] = false
				row["denyReason"] = deny
				items = append(items, row)
				continue
			}
			tok, ierr := tokens.Issue(port, o.Fingerprint.PID, o.Fingerprint.Path, o.Fingerprint.Created)
			if ierr != nil {
				row["killable"] = false
				row["denyReason"] = fmt.Sprintf("确认令牌发放失败：%v", ierr)
				items = append(items, row)
				continue
			}
			issued++
			row["killable"] = true
			row["confirmToken"] = tok
			items = append(items, row)
		}
		return textResult(resultPayload{
			"port": port, "count": len(items), "occupants": items, "tokensIssued": issued,
			"tokenTtlSeconds": int(portkillTokenTTL.Seconds()),
			"nextStep":        fmt.Sprintf("对携带 confirmToken 的目标调用 %s(token)；一次调用至多结束一个进程", toolPortkillExecute),
		})
	}
}

// hasPeer 判 TCP 行的远端是否值得展示（0.0.0.0:0 / [::]:0 是"无远端"的表内填充）。
func hasPeer(r netip.AddrPort) bool {
	if r.Port() != 0 {
		return true
	}
	a := r.Addr()
	return a.IsValid() && a != netip.IPv4Unspecified() && a != netip.IPv6Unspecified()
}

// occupantPayload 把一条占用档案装进模型可见载荷。
func occupantPayload(o portOccupant) resultPayload {
	fp := o.Fingerprint
	row := resultPayload{
		"pid":         fp.PID,
		"processName": filepath.Base(fp.Path),
		"exePath":     fp.Path,
		"endpoints":   o.Endpoints,
	}
	if ts := fileTimeText(fp.Created); ts != "" {
		row["startedAt"] = ts
	}
	return row
}

func portkillPrepareTool() mcp.Tool {
	return mcp.NewTool(toolPortkillPrepare,
		mcp.WithDescription("破坏性工具二段式·第一段（侦察，只读）：查询指定端口的占用进程明细"+
			"（PID/进程名/可执行路径/启动时间/端点清单），并为每个可查杀目标发放一次性确认 token"+
			"（内存态、单次使用、120 秒过期）。本工具不结束任何进程；token 须交 "+
			"guixu_portkill_execute 二次确认后才生效。系统关键进程与归墟自身标记 killable=false 且不发 token。"+
			"双保险前置：需机主在 <数据根>/state/mcp-access.json 写入 {\"portkill\": true} 才放行（默认全关），"+
			"未授权时只返回指引错误、不做任何查询。"),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(false), // 每次调用新发 token，重复调用非无害空转
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithNumber("port", mcp.Required(), mcp.Description("要侦察的端口号（1-65535）")),
	)
}

// ---------- guixu_portkill_execute（消费 token + 指纹复核 + 真查杀） ----------

// portkillExecuteHandler 组第二段处理器——全 MCP 面上唯一具备杀伤力的入口。
// 判序：授权闸（不烧 token）→ 消费 token（一经尝试即单次作废）→
// 现查指纹比对（不符即中止，"现场已变"不抵旧账）→ 通道层红线复查 →
// procexec.KillVerified（平台层句柄内第三重复核后才 TerminateProcess）。
func portkillExecuteHandler(ownRoot string, rel portRelease, tokens *killTokens) server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		root := engine.LocalProcess{OwnRoot: ownRoot}.Root()
		if ok, reason := portkillAllowed(root); !ok {
			// 撤权是机主即时权利：闸关时不产生"令牌被无权通道消耗"的副作用。
			return mcp.NewToolResultError(accessGuidance(root, reason) + "（本次未消耗任何令牌）"), nil
		}
		tokenID, terr := req.RequireString("token")
		if terr != nil {
			return mcp.NewToolResultError(fmt.Sprintf("缺少 token 参数：请先调用 %s 获取一次性确认令牌", toolPortkillPrepare)), nil
		}
		t, valid, why := tokens.Consume(strings.TrimSpace(tokenID))
		if !valid {
			return mcp.NewToolResultErrorf("确认令牌校验失败：%s", why), nil
		}
		current, cerr := rel.Current(t.pid)
		if cerr != nil {
			return mcp.NewToolResultError(fmt.Sprintf(
				"已安全中止：%s 签发时的目标 PID %d 现已不可核身（可能已退出或 PID 被回收）——%v。"+
					"本次令牌已消耗，如需继续请重新 %s。", toolPortkillPrepare, t.pid, cerr, toolPortkillPrepare)), nil
		}
		if msg := fingerprintMismatch(t, current); msg != "" {
			return mcp.NewToolResultError(fmt.Sprintf(
				"已安全中止（防杀错）：%s。本次令牌已消耗，请重新 %s 确认最新占用者。", msg, toolPortkillPrepare)), nil
		}
		if deny := portkillHardDeny(current); deny != "" {
			return mcp.NewToolResultErrorf("拒绝查杀：%s（令牌已消耗）", deny), nil
		}
		res, kerr := rel.Terminate(t.pid, current)
		if kerr != nil {
			return mcp.NewToolResultErrorf("查杀执行失败：%v（令牌已消耗，目标现场请重新侦察）", kerr), nil
		}
		killed := res == procexec.Killed || res == procexec.ClosedGracefully
		message := fmt.Sprintf("%s：PID %d（%s）", res.String(), t.pid, filepath.Base(current.Path))
		if killed {
			message += fmt.Sprintf("，端口 %d 的占用应已释放", t.port)
		}
		return textResult(resultPayload{
			"ok": killed, "outcome": res.String(), "pid": t.pid, "port": t.port,
			"message": message,
		})
	}
}

// fingerprintMismatch 比对待查杀进程"签发时指纹"与"当前实况"：
// 路径按 Windows 语义大小写不敏感全等，创建时间 ticks 精确等（同为 FILETIME，
// 不存在秒位截断的误差空间）；任一读空即异常，直接拒。
func fingerprintMismatch(t *killToken, current procFingerprint) string {
	if t.path == "" || t.created == 0 || current.Path == "" || current.Created == 0 {
		return "签发或当前指纹不完整（路径/创建时间缺失），无从确证同一进程"
	}
	if !strings.EqualFold(current.Path, t.path) {
		return fmt.Sprintf("PID %d 的镜像路径已变（签发时 %s，现在 %s），PID 疑似已被复用", t.pid, t.path, current.Path)
	}
	if current.Created != t.created {
		return fmt.Sprintf("PID %d 的启动时间已变（同路径进程已换世），中止查杀", t.pid)
	}
	return ""
}

func portkillExecuteTool() mcp.Tool {
	return mcp.NewTool(toolPortkillExecute,
		mcp.WithDescription("破坏性工具二段式·第二段（执行，有杀伤力）：消费 "+
			"guixu_portkill_prepare 发放的一次性确认 token，结束该 token 绑定的进程"+
			"（pid+可执行路径+启动时间三重指纹，执行前对系统实况复查；平台层在进程句柄内"+
			"还做第三重复核，防 PID 复用杀错）。令牌单次使用、120 秒过期，过期/已用/现场已变均中止且不补杀。"+
			"双保险：需 <数据根>/state/mcp-access.json 的 portkill 键为 true（默认全关，未授权拒执行不烧令牌）"+
			"且持有本次 prepare 签发的有效令牌；系统关键进程与归墟自身永久拒杀，授权也绕不过。"),
		mcp.WithReadOnlyHintAnnotation(false),
		mcp.WithDestructiveHintAnnotation(true), // 如实申报杀伤面，客户端确认 UI 据此呈现
		mcp.WithIdempotentHintAnnotation(false),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("token", mcp.Required(), mcp.Description("prepare 回执中该目标的一次性确认令牌")),
	)
}
