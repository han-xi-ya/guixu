// Package fileshare 是归墟的「局域网快传」引擎：本机起一个 HTTP 传输站，
// 同网段的手机/电脑用浏览器打开（或扫码）即可互传文件与文本剪贴板。
//
// # 安全边界（对照 hanxi 版补强的点）
//
//   - 随机令牌：每次启动生成一次性 token，访问 URL 与页面都必须带 token，
//     不设"免密局域网共享"这种默认放行档——局域网从来不是可信网络。
//   - 目录白名单：只暴露分享根目录；路径解析过三道检查
//     （filepath.Clean 归一 → IsLocal 段检查 → 前缀比对），穿越尝试如实拒绝。
//   - 有界一切：上传单文件有上限（默认 2 GiB，超限 413），请求体、multipart
//     部件、文本便签的读取全部带上限，不信任任何客户端声明。
//   - 无 CORS：访客页与本服务同源，通配头只会让任意网页借浏览器打局域网端点。
//
// # 分层
//
// 本包零平台依赖（只用标准库 + go:embed 前端），监听网卡枚举、二维码绘制
// 这类 Windows 口径由装配层（cmd/guixu）注入。数值与 URL 一律在本包算好：
// 界面只搬运 Status/Event 里拼好的文案（判据②口径）。
package fileshare

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// DefaultPort 默认监听端口。
//
// 教训（hanxi 版）：80 是低位特权端口，Windows 上常被 IIS/http.sys 占住，
// 被占时的排查与释放还要管理员权限。局域网快传没有"必须 80"的理由，
// 默认就该落在高位非冲突区；被占时 Start 如实报错，绝不静默换端口。
const DefaultPort = 18080

// DefaultMaxUploadBytes 单个上传文件的默认上限（2 GiB，超限返回 413）。
const DefaultMaxUploadBytes int64 = 2 << 30

// maxNoteBytes 文本便签单次提交上限（64 KiB；这是剪贴板互传，不是文档协作）。
const maxNoteBytes = 1 << 16

// maxNotesKept 内存中保留的最近便签条数（页面即时可见，不落任何库）。
const maxNotesKept = 200

// maxEventsKept 传输事件环形缓冲保留条数（供界面日志回看）。
const maxEventsKept = 200

// Config 传输站的静态配置。零值字段取默认值。
type Config struct {
	Port           int      // 监听端口；0 取 DefaultPort，-1 交给系统分配随机高位端口
	ShareDir       string   // 分享根目录（访客只能看到这里的子树）
	InboxDir       string   // 收件夹（上传落盘处）；空则取 ShareDir/inbox
	AllowUpload    *bool    // 允许上传；nil 视为 true
	AllowNote      *bool    // 允许文本便签；nil 视为 true
	MaxUploadBytes int64    // 单文件上限；0 取 DefaultMaxUploadBytes
	HostHints      []string // 本机局域网 IPv4，用于拼访问 URL（由装配层从平台层取好传入）
}

// Event 一次传输审计事件。Text 是后端算好的完整中文文案，界面只搬运。
type Event struct {
	At   time.Time
	Kind string // start / stop / download / upload / note / deny / reject / error
	Text string
}

// Note 一条文本便签（收件箱语义：访客 POST，本机/其他访客即时可见）。
type Note struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	From     string    `json:"from"`
	At       time.Time `json:"-"`
	TimeText string    `json:"timeText"` // 后端算好的时间文案（MM-DD HH:MM）
}

// Status 传输站运行态快照（页面启停卡直接上屏；URL/文案均已由后端拼好）。
type Status struct {
	Running       bool
	Port          int
	Token         string
	URLs          []string // 完整访问地址（含 token 查询参数），后端拼好
	ShareDir      string
	InboxDir      string
	StartedAt     time.Time
	Uploads       int
	Downloads     int
	Notes         int
	BytesUp       int64
	BytesDown     int64
	BytesUpText   string // 累计上行体积（后端格式化）
	BytesDownText string // 累计下行体积（后端格式化）
}

// newToken 生成 12 位十六进制随机令牌（crypto/rand，失败即启动失败，不降级）。
func newToken() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("生成访问令牌失败：%w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// humanBytes 把字节数收成中文界面可直接上屏的体积文案。
// 单位换算只在这里做一次（判据②：界面不许自己换算）。
func humanBytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	f := float64(n)
	i := -1
	for f >= unit && i < len(units)-1 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// foldPaths 报告本系统的路径比较是否应忽略大小写（Windows 语义）。
func foldPaths() bool { return runtime.GOOS == "windows" }

// clientIP 从 RemoteAddr（ip:port）里取纯 IP，取不到就原样返回。
func clientIP(remote string) string {
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return host
	}
	return remote
}

// trimBaseName 把客户端提供的文件名收成安全的最终落盘名：
// 去掉路径成分与 Windows 非法字符，空名兜底成 "file"。
func trimBaseName(name string) string {
	name = filepath.Base(filepath.ToSlash(name))
	var b strings.Builder
	for _, r := range name {
		switch r {
		case '<', '>', ':', '"', '\\', '|', '?', '*':
			b.WriteByte('_')
		default:
			if r < 0x20 {
				b.WriteByte('_')
			} else {
				b.WriteRune(r)
			}
		}
	}
	out := strings.TrimRight(strings.TrimLeft(b.String(), ". "), ". ")
	if out == "" {
		out = "file"
	}
	if len(out) > 120 {
		ext := filepath.Ext(out)
		if len(ext) > 12 {
			ext = ""
		}
		out = out[:120-len(ext)] + ext
	}
	return out
}
