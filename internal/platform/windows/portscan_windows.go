// Package windows 收纳归墟平台层里直接落到本机系统能力的探测。
//
// 本文件的端口探测是**真 socket、真出网**的主动动作：对目标的每个端口发起
// 一次 TCP 连接并立即关闭。它不是"零网络 / 零系统调用"的读表操作——对齐
// 旧实现portscan 模块的并发 connect 口径（默认并发 30、上限 2000、单端口
// 超时 600ms），只做可达性探测，不读取也不改动目标的任何状态。
package windows

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 端口探测的默认与边界（与 旧实现scanner.go 同档，归墟侧单源在此）。
const (
	PortScanDefaultConcurrency = 30
	PortScanMaxConcurrency     = 2000
	PortScanDefaultTimeout     = 600 * time.Millisecond
	MinPortNumber              = 1
	MaxPortNumber              = 65535
)

// PortStatus 单端口探测结果的四档判定。
//
// 判定必须诚实分档（红线：不许把"未取到/未确认"折成"确认"）：
//   - Open     连接建立成功；
//   - Closed   目标明确拒绝（ECONNREFUSED，端口没在监听）；
//   - Timeout  超时未响应（被丢弃或被防火墙静默滤掉，无法进一步区分）；
//   - Failed   其它错误（如目标无法解析、网络不可达），原因原样带在 Note 里。
type PortStatus string

const (
	PortOpen    PortStatus = "open"
	PortClosed  PortStatus = "closed"
	PortTimeout PortStatus = "timeout"
	PortFailed  PortStatus = "failed"
)

// PortResult 单个端口的探测事实。Service 空串表示端口不在常用服务表内，
// 由上层决定话术（界面不自己算数，这里只给后端认定的事实）。
type PortResult struct {
	Port    int
	Status  PortStatus
	Service string
	Latency time.Duration
	Note    string
}

// Summary 一轮扫描的汇总。Open 为 nil 表示"没有发现开放端口"（或压根没探
// 到）——上层按『有/无』两档判，不许直接取用/unwrap（红线 B4 同口径）。
type Summary struct {
	Target  string
	Total   int
	Scanned int
	Open    []PortResult
	Elapsed time.Duration
}

// DialContextFunc 拨号注入点：测试用假拨号器替换真实网络，生产传 nil。
type DialContextFunc func(ctx context.Context, network, address string) (net.Conn, error)

// ScanOptions 扫描参数；零值字段取默认。
type ScanOptions struct {
	Concurrency int
	Timeout     time.Duration
	Dial        DialContextFunc
}

// ParsePorts 解析 "80,443,8000-8005" 形式的端口表达式，返回去重升序切片。
// 区间允许反写（"8005-8000" 等同 "8000-8005"），任何越界/非法片段整串报错，
// 不做静默裁剪——半个表达式被吞掉比报错更难查。
func ParsePorts(raw string) ([]int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("端口范围不能为空")
	}
	seen := make(map[int]bool)
	var ports []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if lo, hi, ok := strings.Cut(part, "-"); ok {
			start, err := strconv.Atoi(strings.TrimSpace(lo))
			if err != nil {
				return nil, fmt.Errorf("无效的起始端口: %s", strings.TrimSpace(lo))
			}
			end, err := strconv.Atoi(strings.TrimSpace(hi))
			if err != nil {
				return nil, fmt.Errorf("无效的结束端口: %s", strings.TrimSpace(hi))
			}
			if start > end {
				start, end = end, start
			}
			if start < MinPortNumber || end > MaxPortNumber {
				return nil, fmt.Errorf("端口超出合法范围 (1-65535): %d-%d", start, end)
			}
			for p := start; p <= end; p++ {
				if !seen[p] {
					seen[p] = true
					ports = append(ports, p)
				}
			}
			continue
		}
		p, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("无效的端口: %s", part)
		}
		if p < MinPortNumber || p > MaxPortNumber {
			return nil, fmt.Errorf("端口超出合法范围 (1-65535): %d", p)
		}
		if !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	if len(ports) == 0 {
		return nil, errors.New("未解析出有效端口")
	}
	sort.Ints(ports)
	return ports, nil
}

// Preset 一组常用端口预设（ Ports 是可直接进 ParsePorts 的表达式）。
type Preset struct {
	Name  string
	Ports string
	Hint  string
}

// PortPresets 常用端口分组，对齐 旧实现presets.go（去掉表情符号，档位不变）。
func PortPresets() []Preset {
	return []Preset{
		{Name: "常用 Web", Ports: "80,443,3000,5000,5173,8000,8080,8081,8443,8888,9000",
			Hint: "标准 HTTP/HTTPS 与常见前后端开发端口"},
		{Name: "数据库与缓存", Ports: "1433,1521,3306,5432,6379,9200,27017",
			Hint: "MySQL、PostgreSQL、Redis、MongoDB、SQL Server、Oracle、ES"},
		{Name: "远程与系统服务", Ports: "21,22,23,53,445,3389,5900",
			Hint: "FTP、SSH、Telnet、DNS、SMB、远程桌面、VNC"},
		{Name: "TOP 100 常见端口", Ports: "20,21,22,23,25,53,67,68,69,80,110,119,123,135,137,138,139,143,161,162,179,389,443,445,465,514,515,587,636,873,990,993,995,1080,1194,1433,1521,1723,2049,2082,2083,2181,3000,3128,3306,3389,3690,4369,5000,5173,5432,5672,5900,5984,6000,6379,6666,7000,7001,8000,8008,8080,8081,8088,8090,8443,8888,9000,9042,9090,9092,9200,9300,9418,9999,10000,11211,15672,27017,27018,28017,50000,50070,61616",
			Hint: "互联网与局域网里最常见的 100 个服务端口"},
		{Name: "系统端口 1-1024", Ports: "1-1024",
			Hint: "操作系统保留的标准协议端口"},
		{Name: "全量 1-65535", Ports: "1-65535",
			Hint: "目标全部 TCP 端口，建议并发调到 300 以上并确保网络稳定"},
	}
}

// portServices 常用端口的服务名推断表（对齐 旧实现KnownPortServices 口径）。
var portServices = map[int]string{
	21:    "ftp",
	22:    "ssh",
	23:    "telnet",
	25:    "smtp",
	53:    "dns",
	80:    "http",
	110:   "pop3",
	135:   "msrpc",
	139:   "netbios-ssn",
	143:   "imap",
	443:   "https",
	445:   "microsoft-ds",
	1080:  "socks5",
	1433:  "ms-sql-s",
	1521:  "oracle",
	3000:  "http(dev)",
	3306:  "mysql",
	3389:  "ms-wbt-server(rdp)",
	5000:  "http(dev)",
	5173:  "vite(http)",
	5432:  "postgresql",
	5900:  "vnc",
	6379:  "redis",
	7000:  "frps",
	7001:  "frps-dashboard",
	8000:  "http-alt",
	8080:  "http-proxy",
	8081:  "http-alt",
	8443:  "https-alt",
	8888:  "http-alt",
	9000:  "http-alt",
	9200:  "elasticsearch",
	27017: "mongodb",
}

// ServiceName 返回常用端口对应的服务名，未知端口给空串。
func ServiceName(port int) string { return portServices[port] }

// Scan 对 target 的 ports 逐个发起 TCP connect 探测。
//
// 真 socket、真出网：每个端口一次连接、连上即关，不做任何写入或读取；
// 目标必须已由上层明确给出（界面只在用户点击后调用，绝不无人值守自动扫）。
// onPort 可被多个 worker 并发回调，实现方自行保证线程安全；传 nil 只汇总。
// 返回的 error 仅在 ctx 取消/超时时非空（此时 Summary 仍是已探部分的真账）。
func Scan(ctx context.Context, target string, ports []int, o ScanOptions, onPort func(PortResult)) (Summary, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return Summary{}, errors.New("探测目标不能为空")
	}
	if strings.ContainsAny(target, " \t/\"'@") {
		return Summary{}, fmt.Errorf("目标 %q 不是单个 IP 或主机名", target)
	}
	if len(ports) == 0 {
		return Summary{}, errors.New("没有可探测的端口")
	}

	// 去重升序兜底：调用方可能直接传手拼的切片，Total 必须与实探数一致。
	work := make([]int, len(ports))
	copy(work, ports)
	sort.Ints(work)
	work = slices.Compact(work)

	concurrency := o.Concurrency
	if concurrency <= 0 {
		concurrency = PortScanDefaultConcurrency
	}
	if concurrency > PortScanMaxConcurrency {
		concurrency = PortScanMaxConcurrency
	}
	timeout := o.Timeout
	if timeout <= 0 {
		timeout = PortScanDefaultTimeout
	}
	dial := o.Dial
	if dial == nil {
		d := net.Dialer{}
		dial = d.DialContext
	}

	var (
		mu        sync.Mutex
		scanned   int
		openPorts []PortResult
		start     = time.Now()
	)

	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(concurrency, len(work)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for port := range jobs {
				if ctx.Err() != nil {
					return
				}
				cctx, cancel := context.WithTimeout(ctx, timeout)
				t0 := time.Now()
				conn, err := dial(cctx, "tcp", net.JoinHostPort(target, strconv.Itoa(port)))
				latency := time.Since(t0)
				if err == nil {
					_ = conn.Close()
				}
				cancel()
				if ctx.Err() != nil && err != nil {
					// 停止引起的失败不算"探过"：不计入 Scanned、不回调，
					// 免得把"没确认"混进判定账里。
					return
				}
				res := PortResult{Port: port, Latency: latency.Round(time.Millisecond)}
				if err == nil {
					res.Status = PortOpen
					res.Service = ServiceName(port)
				} else {
					res.Status, res.Note = classifyDialError(err)
				}
				mu.Lock()
				scanned++
				if res.Status == PortOpen {
					openPorts = append(openPorts, res)
				}
				mu.Unlock()
				if onPort != nil {
					onPort(res)
				}
			}
		}()
	}

dispatch:
	for _, port := range work {
		select {
		case jobs <- port:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()

	// openPorts 是 worker 并发追加的，收尾定序：上屏与复制都要稳定口径。
	sort.Slice(openPorts, func(i, j int) bool { return openPorts[i].Port < openPorts[j].Port })
	sum := Summary{
		Target:  target,
		Total:   len(work),
		Scanned: scanned,
		Open:    openPorts,
		Elapsed: time.Since(start), // 不取整：环回秒扫取整会归零，显示层自己格式化
	}
	return sum, ctx.Err()
}

// classifyDialError 把拨号错误分成"明确拒绝 / 超时未响应 / 其它"三档。
// Windows 下拒绝是 WSAECONNREFUSED(10061)，超时多为 WSAETIMEDOUT(10060)
// 或上下文到期；其余（解析失败、网络不可达）如实归 Failed 带原文。
func classifyDialError(err error) (PortStatus, string) {
	if errors.Is(err, context.DeadlineExceeded) {
		return PortTimeout, "连接超时，端口无响应"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return PortTimeout, "连接超时，端口无响应"
	}
	var errno syscall.Errno
	switch {
	case errors.As(err, &errno) && errno == syscall.ECONNREFUSED:
		return PortClosed, "连接被拒绝，端口未监听"
	case errors.As(err, &errno) && errno == syscall.ETIMEDOUT:
		return PortTimeout, "连接超时，端口无响应"
	}
	return PortFailed, err.Error()
}
