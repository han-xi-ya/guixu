//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	vivaui "github.com/vivaui/viva/ui"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/spec"
	gx "guixu/internal/ui"
)

// 测网速（机主 2026-12-12 批准；同日两轮改版）：延迟 → 下行窗 → 上行窗，一轮约 14 秒。
//
// 版式对齐 speedtest.cn / Cloudflare（机主指定参考）：
//   - 空闲 = 居中大圆「开始测速」钮；开测 = 居中大表盘 + 实时数字；
//   - 下载/上传各配一条实时 sparkline，时延与抖动同行展示；
//   - 节点信息压成两枚圆角信息签（对方 IP/源站 · 线路/协议/本机套接字）；
//   - 线路与自定义源是配角，收在表盘之后。
//
// 口径（页面上照实说，不许演成"运营商达标"）：
//   - 测的是**到单个测速节点的路径带宽**，不代表签约带宽；
//   - 默认节点 Cloudflare 边缘（__down/__up，多年稳定）；自定义下载源兜底，
//     上行对其原样 POST（源不收 POST 就只丢上行腿，下行结果照给）；
//   - 系统代理开着时测出来是"到代理的路"——跟随还是直连由机主选，
//     对端 IP 一栏把真相摊开（走代理时"对方"就是代理）；
//   - 上行只发**随机字节**，不含任何本机内容；日志只存带宽数字。

const (
	speedDefaultBase = "https://speed.cloudflare.com/__down?bytes="
	speedDefaultUp   = "https://speed.cloudflare.com/__up"
	speedConns       = 6               // 单条 TCP 跑不满高带宽，并行拉
	speedChunk       = 8 << 20         // 下行每请求 8 MiB
	speedUpChunk     = 4 << 20         // 上行每请求 4 MiB
	speedWarmup      = 800 * time.Millisecond
	speedWindow      = 6 * time.Second // 热身后的计量窗（下/上各自封顶）
	speedSampleStep  = 250 * time.Millisecond
	speedSparkKeep   = 40 // sparkline 保留的采样点数
)

// speedOpts 是一次测速的全部输入（视图把机主的选择翻成它，核心不认识界面）。
type speedOpts struct {
	Custom  string // 空 = Cloudflare 默认
	Follow  bool   // 跟随系统代理（false = 强制直连）
	Up      bool   // 测上行腿
	Timeout time.Duration
	Now     func() time.Time // 测试注入口；nil = time.Now
}

func (o speedOpts) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// speedPeer 记录本轮真实握上的对端/本地套接字与协商协议（首次连接为准）。
type speedPeer struct {
	mu                   sync.Mutex
	remote, local, proto string
}

func (p *speedPeer) noteConn(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.remote == "" {
		p.remote = c.RemoteAddr().String()
		p.local = c.LocalAddr().String()
	}
}

func (p *speedPeer) noteProto(proto string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.proto == "" {
		p.proto = proto
	}
}

func (p *speedPeer) snap() (remote, local, proto string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.remote, p.local, p.proto
}

// speedResult 是测完给出的全部事实。
type speedResult struct {
	Host       string // 源站域名
	Pings      []time.Duration
	Ping       time.Duration
	Jitter     time.Duration // 3 次延迟的极差（speedtest.cn 同款口径）
	AvgMbps    float64
	PeakMbps   float64
	Bytes      int64
	Window     time.Duration
	UpAvgMbps  float64
	UpPeakMbps float64
	UpBytes    int64
	UpWindow   time.Duration
	UpErr      string // 上行腿单独失败：如实标注，不拖垮整轮
	PeerIP     string // 实际连上的对方（走代理时=代理地址）
	LocalEP    string // 本机套接字地址
	Proto      string // HTTP/1.1 · HTTP/2.0
	ViaProxy   string // 空 = 直连
	OccurredAt time.Time
}

// copyText 给"复制结果"用（不带任何隐私字段）。
func (r speedResult) copyText() string {
	up := fmt.Sprintf("%.1f (%.1f MB/s)", r.UpAvgMbps, r.UpAvgMbps/8)
	if !r.hasUp() {
		up = "—"
	}
	via := "直连"
	if r.ViaProxy != "" {
		via = "经代理 " + r.ViaProxy
	}
	return fmt.Sprintf("%s · %s(%s) · 下 %.1f (%.1f MB/s)/上 %s Mbps · 延迟 %d ms · %s",
		r.OccurredAt.Format("01-02 15:04"), r.Host, r.PeerIP, r.AvgMbps, r.AvgMbps/8, up,
		r.Ping.Milliseconds(), via)
}

func (r speedResult) hasUp() bool { return r.UpAvgMbps > 0 }

// speedURLs 解析输入，给出 下载/上传/测延迟 三个 URL 与源站主机名。
func speedURLs(custom string) (down, up, ping, host string, err error) {
	if custom == "" {
		return speedDefaultBase + strconv.FormatInt(speedChunk, 10), speedDefaultUp,
			speedDefaultBase + "0", "speed.cloudflare.com", nil
	}
	u, err := url.Parse(strings.TrimSpace(custom))
	if err != nil {
		return "", "", "", "", fmt.Errorf("下载源解析失败：%v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "", "", "", errors.New("下载源只收 http(s) 地址")
	}
	if u.Host == "" {
		return "", "", "", "", errors.New("下载源缺主机名")
	}
	return u.String(), u.String(), u.String(), u.Host, nil
}

// speedTransport 给本次测速一套专属连接池（不蹭 DefaultTransport，池子互相污染），
// 并用 DialContext 包一层"记对端"的拨号器——连上谁、从哪个口连，测完摊得出真相。
func speedTransport(o speedOpts, peer *speedPeer, keepalive bool) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if o.Follow {
		tr.Proxy = artifact.SystemProxy
	}
	tr.MaxIdleConnsPerHost = speedConns + 2
	tr.DisableKeepAlives = !keepalive
	tr.IdleConnTimeout = 30 * time.Second
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dialer.DialContext(ctx, network, addr)
		if err == nil {
			peer.noteConn(c)
		}
		return c, err
	}
	return tr
}

// pingRound 量一次"发请求→拿到响应头"的往返（不读体：读体是带宽不是延迟）。
func pingRound(ctx context.Context, client *http.Client, target string) (time.Duration, error) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("测延迟遇到 HTTP %d", resp.StatusCode)
	}
	return time.Since(start), nil
}

// liveCounter 把原子字节数包成 io.Writer（io.Copy 到它 = 边收边数、不留内存）。
type liveCounter struct{ n *atomic.Int64 }

func (w liveCounter) Write(p []byte) (int, error) { w.n.Add(int64(len(p))); return len(p), nil }

// countReader 是上行方向的对应物：边发边数（发送即计量）。
type countReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// blockReader 循环吐同一块随机字节（每 worker 开局生成一次，永不落盘、不含本机数据）。
type blockReader struct {
	block []byte
	off   int
}

func newBlockReader() (*blockReader, error) {
	b := make([]byte, 1<<20)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return &blockReader{block: b}, nil
}

func (b *blockReader) Read(p []byte) (int, error) {
	n := copy(p, b.block[b.off:])
	b.off += n
	if b.off >= len(b.block) {
		b.off = 0
	}
	return n, nil
}

// speedCore 编排 延迟→下行→上行；视图与测试都只调 run。
type speedCore struct{}

func (speedCore) run(parent context.Context, o speedOpts, live func(phase string, bytes int64, mbps float64)) (speedResult, error) {
	down, up, pingURL, host, err := speedURLs(o.Custom)
	if err != nil {
		return speedResult{}, err
	}
	ctx, cancel := context.WithTimeout(parent, o.Timeout)
	defer cancel()
	res := speedResult{Host: host, OccurredAt: o.now()}
	peer := &speedPeer{}

	if o.Follow {
		if probe, perr := url.Parse(down); perr == nil {
			if px, xerr := artifact.SystemProxy(&http.Request{URL: probe}); xerr != nil {
				return speedResult{}, fmt.Errorf("系统代理配置读不动：%v", xerr)
			} else if px != nil {
				res.ViaProxy = px.Host
			}
		}
	}

	// 1) 延迟：3 次独立连接（排除复用红利）。
	{
		client := &http.Client{Transport: speedTransport(o, peer, false)}
		for range 3 {
			if err := ctx.Err(); err != nil {
				return speedResult{}, err
			}
			rtt, perr := pingRound(ctx, client, pingURL)
			if perr != nil {
				return speedResult{}, fmt.Errorf("延迟探测失败：%v", perr)
			}
			res.Pings = append(res.Pings, rtt)
		}
		client.CloseIdleConnections()
		res.Ping = res.Pings[0]
		lo, hi := res.Pings[0], res.Pings[0]
		for _, r := range res.Pings[1:] {
			if r < res.Ping {
				res.Ping = r
			}
			if r < lo {
				lo = r
			}
			if r > hi {
				hi = r
			}
		}
		res.Jitter = hi - lo
		if live != nil {
			live("延迟", res.Ping.Milliseconds(), 0) // 视图据此先亮延迟列
		}
	}

	// 2) 下行窗。
	if err := speedWindowRun(ctx, speedLeg{
		method: http.MethodGet, url: down, chunk: speedChunk,
		phase: "下行", live: live,
	}, o, peer, &res); err != nil {
		return speedResult{}, err
	}

	// 3) 上行窗（腿级失败：下行数字照给，上行如实标失败）。
	if o.Up {
		if err := speedWindowRun(ctx, speedLeg{
			method: http.MethodPost, url: up, chunk: speedUpChunk,
			phase: "上行", live: live,
		}, o, peer, &res); err != nil {
			if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return res, err // 整体取消：不再追腿
			}
			res.UpErr = err.Error()
		}
	}

	res.PeerIP, res.LocalEP, res.Proto = peer.snap()
	return res, nil
}

type speedLeg struct {
	method, url string
	chunk       int64
	phase       string
	live        func(string, int64, float64)
}

// speedWindowRun 跑一条腿：并发循环请求 + 250ms 采样 + 窗满封顶收流。
// 结果按腿类型写回 res 的下行或上行字段。
func speedWindowRun(ctx context.Context, leg speedLeg, o speedOpts, peer *speedPeer, res *speedResult) error {
	total := &atomic.Int64{}
	var mu sync.Mutex
	var samples []speedSample
	var failErr error
	var failOnce sync.Once
	client := &http.Client{Transport: speedTransport(o, peer, true)}
	defer client.CloseIdleConnections()

	start := o.now()
	span := speedWarmup + speedWindow
	// 计量窗封顶：到点主动收流。不封顶会一路跑到 ctx 超时（实测跑成 16 秒），
	// 均值被尾段稀释，数字就不是"窗内速率"了。
	windowCtx, stopWorkers := context.WithCancel(ctx)
	defer stopWorkers()

	block, err := newBlockReader()
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for range speedConns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 256<<10)
			for ctx.Err() == nil && windowCtx.Err() == nil {
				req, err := http.NewRequestWithContext(windowCtx, leg.method, leg.url, nil)
				if err != nil {
					failOnce.Do(func() { failErr = err })
					return
				}
				if leg.method == http.MethodPost {
					// 每请求独占一个计数流；块内容循环复用，永不触本机数据。
					lr := io.LimitReader(&countReader{r: &blockReader{block: block.block}, n: total}, leg.chunk)
					req.Body = io.NopCloser(lr)
					req.ContentLength = leg.chunk
				}
				resp, err := client.Do(req)
				if err != nil {
					// 窗满/取消的断流是常规收尾，只有活上下文里断才算失败。
					if ctx.Err() == nil && windowCtx.Err() == nil {
						failOnce.Do(func() { failErr = err })
					}
					return
				}
				peer.noteProto(resp.Proto)
				if leg.method == http.MethodPost {
					_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				} else {
					n, cerr := io.CopyBuffer(liveCounter{total}, resp.Body, buf)
					if cerr != nil && ctx.Err() == nil && windowCtx.Err() == nil {
						resp.Body.Close()
						failOnce.Do(func() { failErr = fmt.Errorf("下载中断（%d 字节后）：%v", n, cerr) })
						return
					}
				}
				resp.Body.Close()
			}
		}()
	}

	sampler := time.NewTicker(speedSampleStep)
	defer sampler.Stop()
window:
	for {
		select {
		case <-ctx.Done():
			break window
		case at := <-sampler.C:
			mu.Lock()
			samples = append(samples, speedSample{at: at, bytes: total.Load()})
			mu.Unlock()
			if leg.live != nil {
				avg, _, _ := speedReadingsFull(snapshot(&mu, &samples), speedWarmup)
				if avg > 0 {
					leg.live(leg.phase, total.Load(), avg)
				}
			}
			if !at.Before(start.Add(span)) {
				stopWorkers()
				break window
			}
		}
	}
	mu.Lock()
	samples = append(samples, speedSample{at: o.now(), bytes: total.Load()})
	mu.Unlock()
	wg.Wait()
	if failErr != nil {
		return failErr
	}
	if err := ctx.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s被取消（已传 %.1f MB）", leg.phase, float64(total.Load())/(1<<20))
	}

	avg, peak, measured := speedReadingsFull(samples, speedWarmup)
	if leg.method == http.MethodPost {
		res.UpBytes, res.UpWindow, res.UpAvgMbps, res.UpPeakMbps = total.Load(), measured, avg, peak
	} else {
		res.Bytes, res.Window, res.AvgMbps, res.PeakMbps = total.Load(), measured, avg, peak
	}
	if measured <= 0 {
		return fmt.Errorf("%s窗口太短没测出速率——源站回得太快或太快断", leg.phase)
	}
	if avg <= 0 {
		return fmt.Errorf("%s计量窗内没收到数据——连接可能只立上了架子", leg.phase)
	}
	return nil
}

type speedSample struct {
	at    time.Time
	bytes int64
}

func snapshot(mu *sync.Mutex, samples *[]speedSample) []speedSample {
	mu.Lock()
	defer mu.Unlock()
	out := make([]speedSample, len(*samples))
	copy(out, *samples)
	return out
}

// speedReadingsFull 是速率数学的单源：
//   - 取第一个 at ≥ start+warmup 的样本为基线（start = 首样本）；
//   - 均值 = (末-基线)/(末时-基线时)；
//   - 峰值 = 窗内相邻样本的最大斜率（250ms 粒度，抓得住 1 秒级突发）。
func speedReadingsFull(samples []speedSample, warmup time.Duration) (avg, peak float64, measured time.Duration) {
	if len(samples) < 2 {
		return 0, 0, 0
	}
	base := samples[0].at
	end := samples[len(samples)-1].at
	if end.Sub(base) <= warmup {
		return 0, 0, 0
	}
	idx := 0
	for i, s := range samples {
		if s.at.Sub(base) >= warmup {
			idx = i
			break
		}
	}
	if idx >= len(samples)-1 {
		return 0, 0, 0
	}
	start, last := samples[idx], samples[len(samples)-1]
	dt := last.at.Sub(start.at)
	if dt <= 0 {
		return 0, 0, 0
	}
	avg = float64(last.bytes-start.bytes) * 8 / dt.Seconds() / 1e6
	if avg < 0 {
		avg = 0
	}
	for i := idx + 1; i < len(samples); i++ {
		gap := samples[i].at.Sub(samples[i-1].at)
		if gap <= 0 {
			continue
		}
		if v := float64(samples[i].bytes-samples[i-1].bytes) * 8 / gap.Seconds() / 1e6; v > peak {
			peak = v
		}
	}
	if peak < avg {
		peak = avg
	}
	return avg, peak, dt
}

// ---- 历史记录：<root>/state/speedtest-history.json（只存带宽数字）----

const speedHistoryFile = "speedtest-history.json"
const speedHistoryKeep = 10

type speedRecord struct {
	At     string  `json:"at"`
	Mbps   float64 `json:"mbps"`
	Peak   float64 `json:"peak"`
	Up     float64 `json:"up,omitempty"`
	PingMS int64   `json:"ping_ms"`
	Via    string  `json:"via"`
	Host   string  `json:"host"`
	PeerIP string  `json:"peer_ip,omitempty"`
}

func speedHistoryPath() string { return filepath.Join(dataroot.StateDir(), speedHistoryFile) }

func loadSpeedHistory() []speedRecord {
	b, err := os.ReadFile(speedHistoryPath())
	if err != nil {
		return nil
	}
	var out []speedRecord
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	if len(out) > speedHistoryKeep {
		out = out[:speedHistoryKeep]
	}
	return out
}

func appendSpeedHistory(r speedResult) {
	rec := speedRecord{
		At:   r.OccurredAt.Format(time.RFC3339),
		Mbps: r.AvgMbps, Peak: r.PeakMbps, Up: r.UpAvgMbps,
		PingMS: r.Ping.Milliseconds(), Host: r.Host, PeerIP: r.PeerIP,
		Via: "直连",
	}
	if r.ViaProxy != "" {
		rec.Via = "代理 " + r.ViaProxy
	}
	list := append([]speedRecord{rec}, loadSpeedHistory()...)
	if len(list) > speedHistoryKeep {
		list = list[:speedHistoryKeep]
	}
	b, err := json.MarshalIndent(list, "", " ")
	if err != nil {
		return
	}
	path := speedHistoryPath()
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// ---- 外网站点延迟（机主 2026-12-12 追加）----
//
// 固定站点名单是数据；探测 = 对 https 根路径发一次 GET、收到响应头即止
// （量的是"出网到对端回话"的往返，不读取页面内容）。线路跟随页面上的
// 「跟随系统代理 / 强制直连」选择——挂着 FlClash 时走代理才测得到 Google。

type siteLatency struct {
	Name, Host string
}

var speedSites = []siteLatency{
	{"GitHub", "github.com"},
	{"Google", "google.com"},
	{"YouTube", "youtube.com"},
	{"X", "x.com"},
	{"ChatGPT", "chatgpt.com"},
	{"Discord", "discord.com"},
}

const siteProbeTimeout = 3 * time.Second

// probeSiteLatency 量一次站点的响应头往返；失败原样返回错误。
// 超时由调用方给（界面用 siteProbeTimeout；测试给宽裕值，防并行负载饿死回环）。
func probeSiteLatency(ctx context.Context, target string, follow bool, timeout time.Duration) (time.Duration, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	if follow {
		tr.Proxy = artifact.SystemProxy
	}
	tr.DisableKeepAlives = true
	tr.TLSHandshakeTimeout = timeout
	client := &http.Client{Transport: tr}
	defer client.CloseIdleConnections()
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	rtt := time.Since(start)
	if resp.StatusCode >= 400 {
		return rtt, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return rtt, nil
}

type siteProbeResult struct {
	item siteLatency
	ms   int64
	err  string
	done bool
}

// ---- 视图（版式对齐 speedtest.cn：居中大圆钮/表盘 + 曲线 + 信息签）----

func newSpeedtestView(inv *vivaapp.Invalidator, pageLife context.Context, autoProbe bool) func(vivaui.C) {
	follow := true
	withUp := true
	custom := ""
	var mu sync.Mutex
	running := false
	phase := "" // 延迟 / 下行中 / 上行中
	liveBytes := int64(0)
	liveMbps := 0.0
	downFinal := 0.0 // 上行腿开始时冻结下行读数（腿已完成，不许显示成空）
	pingDoneMS := int64(0)
	var sparkDown, sparkUp []float64
	viewUp := false
	var last speedResult
	lastErr := ""
	siteResults := make([]siteProbeResult, len(speedSites))
	for i, s := range speedSites {
		siteResults[i] = siteProbeResult{item: s}
	}
	sitesBusy := false
	history := loadSpeedHistory()
	done := make(chan struct{}, 1)
	cancelRun := func() {}
	probeSites := func() {
		mu.Lock()
		if sitesBusy {
			mu.Unlock()
			return
		}
		sitesBusy = true
		for i, s := range speedSites {
			siteResults[i] = siteProbeResult{item: s}
		}
		f := follow
		mu.Unlock()
		go func() {
			var wg sync.WaitGroup
			for i, s := range speedSites {
				wg.Add(1)
				go func(i int, s siteLatency) {
					defer wg.Done()
					rtt, perr := probeSiteLatency(pageLife, "https://"+s.Host, f, siteProbeTimeout)
					mu.Lock()
					siteResults[i] = siteProbeResult{item: s, ms: rtt.Milliseconds(), done: true}
					if perr != nil {
						siteResults[i].err = perr.Error()
					}
					mu.Unlock()
					inv.Invalidate()
				}(i, s)
			}
			wg.Wait()
			mu.Lock()
			sitesBusy = false
			mu.Unlock()
			inv.Invalidate()
		}()
	}
	sitesAutoPending := autoProbe // 进页自动探测只做一次；测试环境 autoProbe=false 不许出网
	startRun := func() {
		mu.Lock()
		running, phase, last, lastErr, liveMbps, liveBytes, pingDoneMS, viewUp = true, "延迟", speedResult{}, "", 0, 0, 0, false
		sparkDown, sparkUp, downFinal = nil, nil, 0
		mu.Unlock()
		probeSites() // 每轮测速顺带刷新外站延迟
		go func() {
			ctx, cancel := context.WithCancel(pageLife)
			mu.Lock()
			cancelRun = cancel
			mu.Unlock()
			defer cancel()
			out, err := speedCore{}.run(ctx, speedOpts{Custom: strings.TrimSpace(custom), Follow: follow, Up: withUp, Timeout: 25 * time.Second},
				func(p string, n int64, mbps float64) {
					mu.Lock()
					if p == "下行" && mbps > 0 {
						downFinal = mbps
					}
					liveBytes, liveMbps = n, mbps
					switch {
					case p == "延迟":
						pingDoneMS, phase = n, "延迟"
					case mbps > 0:
						phase = p + "中"
						if p == "下行" {
							sparkDown = appendSpark(sparkDown, mbps)
						} else {
							sparkUp = appendSpark(sparkUp, mbps)
						}
					}
					mu.Unlock()
					inv.Invalidate()
				})
			mu.Lock()
			if err != nil {
				lastErr = err.Error()
			} else {
				last = out
				appendSpeedHistory(out)
				history = loadSpeedHistory()
			}
			mu.Unlock()
			done <- struct{}{}
			inv.Invalidate()
		}()
	}
	return func(c vivaui.C) {
		select {
		case <-done:
			mu.Lock()
			running = false
			phase = ""
			mu.Unlock()
		default:
		}
		shell := gx.PageShell{
			ID:      spec.FeatureSpeedtest,
			Kind:    "网络工具",
			Title:   "测网速",
			Summary: "对固定测速节点跑一轮 延迟→下行→上行（每腿约 7 秒、有界流量）：出结果是到该节点的路径带宽，不等于运营商签约速度。下行只拉、上行只发随机字节，不读取也不发送任何本机内容。",
			Scroll:  func(string) string { return "滚动测速页" },
		}
		shell.View(c, func(string) {
			if sitesAutoPending {
				sitesAutoPending = false
				probeSites()
			}
			mu.Lock()
			isRun, ph, lb, lm := running, phase, liveBytes, liveMbps
			pingMS, res, errTxt := pingDoneMS, last, lastErr
			sd, su := append([]float64(nil), sparkDown...), append([]float64(nil), sparkUp...)
			sr, sBusy := append([]siteProbeResult(nil), siteResults...), sitesBusy
			mu.Unlock()
			tk := c.Theme()
			idle := !isRun && res.AvgMbps == 0

			shown := 0.0
			switch {
			case isRun && lm > 0:
				shown = lm
			case !isRun && res.AvgMbps > 0:
				if viewUp && res.hasUp() {
					shown = res.UpAvgMbps
				} else {
					shown = res.AvgMbps
				}
			}
			if shown > 999.5 {
				shown = 999.5
			}

			// 各腿读数：主数 Mbps、副数 MB/s 同时给（机主裁定两个都要）。
			downVal, downSub := "—", ""
			switch {
			case isRun && ph == "下行中":
				downVal, downSub = fmt.Sprintf("%.2f", lm), fmt.Sprintf("≈ %.1f MB/s · %.0f MB", lm/8, float64(lb)/(1<<20))
			case isRun && ph == "上行中" && downFinal > 0:
				downVal, downSub = fmt.Sprintf("%.2f", downFinal), fmt.Sprintf("≈ %.1f MB/s · 已测", downFinal/8)
			case !isRun && res.AvgMbps > 0:
				downVal, downSub = fmt.Sprintf("%.2f", res.AvgMbps), fmt.Sprintf("≈ %.1f MB/s · 峰值 %.0f · %.1fs/%.0fMB", res.AvgMbps/8, res.PeakMbps, res.Window.Seconds(), float64(res.Bytes)/(1<<20))
			}
			upVal, upSub, upBad := "—", "", false
			switch {
			case isRun && ph == "上行中":
				upVal, upSub = fmt.Sprintf("%.2f", lm), fmt.Sprintf("≈ %.1f MB/s · %.0f MB", lm/8, float64(lb)/(1<<20))
			case !isRun && res.hasUp():
				upVal, upSub = fmt.Sprintf("%.2f", res.UpAvgMbps), fmt.Sprintf("≈ %.1f MB/s · 峰值 %.0f · %.0fMB", res.UpAvgMbps/8, res.UpPeakMbps, float64(res.UpBytes)/(1<<20))
			case !isRun && res.UpErr != "":
				upVal, upSub, upBad = "失败", "上行腿没走通", true
			}
			pingVal, jitterVal := "—", "—"
			switch {
			case pingMS > 0:
				pingVal = fmt.Sprintf("%d", pingMS)
			}
			if !isRun && res.Ping > 0 {
				pingVal = fmt.Sprintf("%d", res.Ping.Milliseconds())
				jitterVal = fmt.Sprintf("%.2f", res.Jitter.Seconds()*1000)
			}

			gx.Card(c.Key("测速盘")).Children(func() {
				// 曲线尺寸跟着窗口走：默认窗收小一档求协调，全屏铺满右列。
				sparkW := (c.Bounds().Width - 340 - 24 - 64) * 0.85
				if sparkW > 620 {
					sparkW = 620
				}
				if sparkW < 220 {
					sparkW = 220
				}
				sparkH := sparkW / 6
				vivaui.Column(c).FillWidth().Gap(14).Items(vivaui.Center).Children(func() {
					if idle {
						// 空闲 = m.speedtest.cn 同款：渐变实心大圆 + 圆内「测速」。
						btn := vivaui.Stack(c.Key("start-circle")).Size(168, 168).Radius(84)
						btn.HitWith(vivaui.ID(c.Key("start-hit")), "开始测速", gfx.HitOptions{Role: gfx.RoleButton})
						btn.Children(func() {
							vivaui.Icon(c.Key("start-fill"), speedCircleIcon(
								gfx.RGB24(0x2dd4bf), gfx.RGB24(0x0ea5a0))).Size(168, 168)
							vivaui.Row(c).Fill().Items(vivaui.Center).Justify(vivaui.Center).Children(func() {
								vivaui.Text(c, "测速").FontSize(c.Theme().Metrics.ScaledText(24)).Bold().Color(gfx.RGB24(0xffffff))
							})
						})
						if btn.Clicked() {
							startRun()
						}
						idleHost := "speed.cloudflare.com"
						if cstr := strings.TrimSpace(custom); cstr != "" {
							if u, uerr := url.Parse(cstr); uerr == nil && u.Host != "" {
								idleHost = u.Host
							}
						}
						vivaui.Text(c, idleHost+" · 测速节点 · 等待开始").Mono().Muted().FontSize(c.Theme().Metrics.ScaledText(11))
					} else {
						// 跑动态 = 参考图版式：左环盘（圆心大数字 + 下方时延/抖动行），右下载/上传两行曲线。
						// Row 不换行（Flow 会在默认窗宽把右列挤到表盘下面）。
						vivaui.Row(c).FillWidth().Gap(24).Items(vivaui.Start).Children(func() {
							left := c.Key("hero-left")
							vivaui.Column(left).Width(340).Gap(12).Children(func() {
								vivaui.Stack(left.Key("gauge")).Size(320, 320).Children(func() {
									vivaui.Icon(left.Key("dial"), gaugeIcon(shown, tk.Hover, tk.MutedForeground.WithAlpha(0.35), gfx.RGB24(0xffffff))).Size(320, 320)
									// 环内数字刻度（参考图同款）：满尺寸列 + 内边距把每个数字摆到环上。
									for _, lv := range gaugeLabelVals {
										x, y := gaugePoint(gaugeAngle(lv), gaugeR-gaugeBand-13)
										label := strconv.FormatFloat(lv, 'f', -1, 64)
										w := float32(len(label)*7 + 4)
										g := left.Key("tick-" + label)
										vivaui.Column(g).Fill().PadLeft(float32(x)*1.6-w/2).PadTop(float32(y)*1.6-8).Children(func() {
											vivaui.Text(g, label).FontSize(c.Theme().Metrics.ScaledText(10)).Weight(vivaui.WeightMedium).Muted()
										})
									}
									// 结果态角标：告诉机主这块盘现在显示哪条腿、可以点。
									if !isRun && res.AvgMbps > 0 {
										tag := "下载"
										if viewUp && res.hasUp() {
											tag = "上传"
										}
										vivaui.Column(left).Fill().Items(vivaui.End).Children(func() {
											vivaui.Text(left.Key("leg-badge"), tag).FontSize(c.Theme().Metrics.ScaledText(10)).Bold().
												Color(tk.PrimaryForeground).Background(tk.Primary).PadX(8).PadY(2).Radius(999).MarginTop(10).MarginRight(14)
										})
									}
									vivaui.Column(left).Fill().Gap(2).Items(vivaui.Center).Justify(vivaui.Center).Children(func() {
										vivaui.Text(left, fmt.Sprintf("%.2f", shown)).FontSize(c.Theme().Metrics.ScaledText(40)).Bold()
										vivaui.Text(left, "Mbps").FontSize(c.Theme().Metrics.ScaledText(12)).Muted()
										vivaui.Text(left, fmt.Sprintf("≈ %.2f MB/s", shown/8)).FontSize(c.Theme().Metrics.ScaledText(11)).Muted()
									})
								})
								vivaui.Flow(left).FillWidth().Gap(28).Items(vivaui.Center).Children(func() {
									stat := func(label, val string) {
										g := left.Key("ping-" + label)
										vivaui.Column(g).Gap(2).Children(func() {
											vivaui.Text(g, label).FontSize(c.Theme().Metrics.ScaledText(10)).Muted()
											vivaui.Text(g, val).FontSize(c.Theme().Metrics.ScaledText(15)).Bold()
										})
									}
									stat("时延/ms", pingVal)
									stat("抖动/ms", jitterVal)
								})
							})
							right := c.Key("hero-right")
							vivaui.Column(right).Grow(1).Gap(18).Children(func() {
								leg := func(label, val, sub string, spark []float64, line gfx.Color, active, bad, canSwitch, up bool) {
									g := right.Key("leg-" + label)
									col := vivaui.Column(g).Gap(6)
									// 测完点整块（数字+曲线）把表盘切到这条腿——归墟补的交互。
									// 内部子元素必须用派生键：与父同键会顶掉 HitWith 的 ID，点击落空。
									if canSwitch {
										col = col.HitWith(vivaui.ID(g), "表盘切到"+label, gfx.HitOptions{Role: gfx.RoleButton, Selected: viewUp == up})
									}
									col.Children(func() {
										vivaui.Flow(g.Key("row")).Gap(12).Items(vivaui.End).Children(func() {
											vivaui.Column(g.Key("txt")).Gap(2).Children(func() {
												head := vivaui.Text(g, label).FontSize(c.Theme().Metrics.ScaledText(11))
												if active {
													head.Color(line).Bold()
												} else {
													head.Muted()
												}
												v := vivaui.Text(g, val).FontSize(c.Theme().Metrics.ScaledText(24)).Bold()
												switch {
												case bad:
													v.Color(c.Theme().Danger)
												case active:
													v.Color(line)
												}
											})
											if sub != "" {
												vivaui.Text(g.Key("sub"), sub).Muted().FontSize(c.Theme().Metrics.ScaledText(10))
											}
										})
										if len(spark) > 1 {
											vivaui.Icon(g.Key("spark"), sparkIcon(spark, line, tk.Border)).Size(sparkW, sparkH).Color(line)
										}
									})
									if canSwitch && col.Clicked() {
										viewUp = up
									}
								}
								leg("下载 Mbps", downVal, downSub, sd, gaugeSegBlue, isRun && ph == "下行中", false,
									!isRun && res.AvgMbps > 0, false)
								leg("上传 Mbps", upVal, upSub, su, gaugeSegPurple, isRun && ph == "上行中", upBad,
									!isRun && res.hasUp(), true)
							})
						})
					}

					// 外站延迟胶囊：并入表盘卡（进页自动探测、每轮测速刷新），不通悬停看原因。
					vivaui.Flow(c.Key("site-pills")).FillWidth().Gap(8).Items(vivaui.Center).Children(func() {
						for _, r := range sr {
							g := c.Key("site-" + r.item.Host)
							cellTxt, cellColor, cellHint := "未测", c.Theme().MutedForeground, ""
							switch {
							case !r.done && sBusy:
								cellTxt = "…"
							case r.done && r.err != "":
								cellTxt, cellColor, cellHint = "不通", c.Theme().Danger, r.err
							case r.done:
								cellColor = c.Theme().Danger
								switch {
								case r.ms < 200:
									cellColor = c.Theme().Success
								case r.ms < 600:
									cellColor = c.Theme().WarningColor()
								}
								cellTxt = fmt.Sprintf("%d ms", r.ms)
							}
							pill := vivaui.Row(g).Gap(7).Items(vivaui.Center).PadX(12).PadY(6).Radius(999).
								Border(1, tk.Border).Background(tk.Hover)
							if cellHint != "" {
								// Tooltip 认 Hit 身份（裸容器直接挂会 panic），补一枚透明命中。
								pill = pill.HitWith(vivaui.ID(g), r.item.Name+" 探测失败", gfx.HitOptions{Role: gfx.RoleGroup}).Tooltip(cellHint)
							}
							pill.Children(func() {
								vivaui.Text(g, r.item.Name).Bold().FontSize(c.Theme().Metrics.ScaledText(11))
								vivaui.Text(g, cellTxt).Mono().Color(cellColor).FontSize(c.Theme().Metrics.ScaledText(11)).Bold()
							})
						}
						rb := vivaui.Button(c.Key("probe-sites"), "重新探测").Small().Outline()
						if sBusy {
							rb = rb.Disabled(true)
						}
						if rb.Clicked() {
							probeSites()
						}
					})

					// 连接真相压成一行小字（两枚胶囊版被机主否了）。
					if !isRun && res.AvgMbps > 0 {
						via := "直连"
						if res.ViaProxy != "" {
							via = "经代理 " + res.ViaProxy
						}
						conn := fmt.Sprintf("%s · 对方 %s · %s · %s · 本机 %s", res.Host, res.PeerIP, via, res.Proto, res.LocalEP)
						vivaui.Text(c, conn).Mono().Muted().FontSize(c.Theme().Metrics.ScaledText(11))
					}

					// 运行控制 / 收尾操作。
					vivaui.Flow(c).Gap(10).Items(vivaui.Center).Children(func() {
						if isRun {
							cb := vivaui.Button(c.Key("cancel"), "取消").Outline()
							if cb.Clicked() {
								mu.Lock()
								cancelRun()
								mu.Unlock()
							}
							vivaui.Text(c, fmt.Sprintf("%s… 已传 %.1f MB", ph, float64(lb)/(1<<20))).Muted()
						} else if !idle {
							again := vivaui.Button(c.Key("start"), "再测一次")
							if again.Clicked() {
								startRun()
							}
							cp := vivaui.Button(c.Key("copy-speed"), "复制结果").Outline()
							if cp.Clicked() {
								if err := vivaui.SetClipboardText(res.copyText()); err != nil {
									vivaui.Text(c, "复制失败："+err.Error()).Color(c.Theme().Danger)
								}
							}
							// 复位：清掉本轮结果回到大圆待机页（记录留在历史卡，不删）。
							rst := vivaui.Button(c.Key("reset"), "复位").Outline()
							if rst.Clicked() {
								mu.Lock()
								last, lastErr = speedResult{}, ""
								sparkDown, sparkUp, downFinal = nil, nil, 0
								pingDoneMS, liveMbps, liveBytes, viewUp, phase = 0, 0, 0, false, ""
								mu.Unlock()
							}
						}
					})
					if errTxt != "" && !isRun {
						vivaui.Wrap(c, "这次没测成："+errTxt).Color(c.Theme().Danger)
					}
				})
			})

			// 最近记录（机主裁定放线路与源上面）。
			if len(history) > 0 {
				gx.SectionCard(c, "最近记录", func() {
					// 表头标单位：数值列主 Mbps、括注 MB/s。
					vivaui.Row(c.Key("hist-head")).FillWidth().Gap(10).Children(func() {
						vivaui.Text(c, "时间").Muted().Width(92).FontSize(c.Theme().Metrics.ScaledText(10))
						vivaui.Text(c, "下载 Mbps").Muted().Width(128).FontSize(c.Theme().Metrics.ScaledText(10))
						vivaui.Text(c, "上传 Mbps").Muted().Width(128).FontSize(c.Theme().Metrics.ScaledText(10))
						vivaui.Text(c, "时延").Muted().Width(64).FontSize(c.Theme().Metrics.ScaledText(10))
						vivaui.Text(c, "线路").Muted().FontSize(c.Theme().Metrics.ScaledText(10))
					})
					for _, h := range history {
						g := c.Key("hist-" + h.At)
						vivaui.Row(g).FillWidth().Gap(10).Items(vivaui.Center).Children(func() {
							vivaui.Text(g, shortAt(h.At)).Muted().Width(92).FontSize(c.Theme().Metrics.ScaledText(11))
							vivaui.Text(g, fmt.Sprintf("↓ %.0f · %.1fMB/s", h.Mbps, h.Mbps/8)).Mono().Bold().Color(gaugeSegBlue).Width(128)
							if h.Up > 0 {
								vivaui.Text(g, fmt.Sprintf("↑ %.0f · %.1fMB/s", h.Up, h.Up/8)).Mono().Bold().Color(gaugeSegPurple).Width(128)
							} else {
								vivaui.Text(g, "↑ —").Mono().Width(128).Muted()
							}
							vivaui.Text(g, fmt.Sprintf("%d ms", h.PingMS)).Mono().Muted().Width(64).FontSize(c.Theme().Metrics.ScaledText(11))
							vivaui.Text(g, h.Via).Muted().Grow(1).FontSize(c.Theme().Metrics.ScaledText(11))
						})
					}
					if vivaui.Button(c.Key("clear-speed"), "清空记录").Outline().Small().Clicked() {
						_ = os.Remove(speedHistoryPath())
						history = nil
					}
				})
			}

			gx.SectionCard(c, "线路与源", func() {
				vivaui.Flow(c).FillWidth().Gap(6).Items(vivaui.Center).Children(func() {
					f := vivaui.Button(c.Key("follow"), "跟随系统代理").Small()
					if !follow {
						f = f.Outline()
					}
					if f.Clicked() && !isRun {
						follow = true
					}
					d := vivaui.Button(c.Key("direct"), "强制直连").Small()
					if follow {
						d = d.Outline()
					}
					if d.Clicked() && !isRun {
						follow = false
					}
					u := vivaui.Button(c.Key("up"), "含上行").Small()
					if !withUp {
						u = u.Outline()
					}
					if u.Clicked() && !isRun {
						withUp = !withUp
					}
				})
				vivaui.Wrap(c, "开着 FlClash 之类的代理时：跟随=测「到代理的路」（对端 IP 就是代理），直连=测本机出口。").Muted()
				vivaui.Text(c, "自定义下载源（留空 = Cloudflare 边缘；上行对其原样 POST）").Bold()
				vivaui.TextField(c.Key("custom"), &custom, "http(s)://…", "只收 http(s)，测的就是这个地址的吞吐").Disabled(isRun)
			})
		})
	}
}

// appendSpark 追加 sparkline 采样并裁到最近 speedSparkKeep 点。
func appendSpark(s []float64, v float64) []float64 {
	s = append(s, v)
	if len(s) > speedSparkKeep {
		s = s[len(s)-speedSparkKeep:]
	}
	return s
}

// shortAt 把 RFC3339 剪成 "MM-DD HH:MM"（坏输入原样返回，不吞）。
func shortAt(s string) string {
	if len(s) >= 16 && s[10] == 'T' {
		return s[5:10] + " " + s[11:16]
	}
	return s
}
