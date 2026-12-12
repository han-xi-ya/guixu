//go:build windows

package main

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
)

// TestSpeedReadingsMath：热身丢弃、均值/峰值/窗长的速率数学（合成采样，不碰网）。
func TestSpeedReadingsMath(t *testing.T) {
	t0 := time.Now()
	// 热身 0–0.8s；窗口 0.8s–6.8s：(170-100)MiB×8/6s ≈ 97.9 Mbps；中段有一秒 20MiB 突发。
	samples := []speedSample{
		{t0, 0},
		{t0.Add(400 * time.Millisecond), 50 << 20},
		{t0.Add(800 * time.Millisecond), 100 << 20}, // 基线
		{t0.Add(1800 * time.Millisecond), 110 << 20},
		{t0.Add(2800 * time.Millisecond), 130 << 20}, // 这一秒 20MiB → 峰值 ≈167.8
		{t0.Add(6800 * time.Millisecond), 170 << 20},
	}
	avg, peak, measured := speedReadingsFull(samples, speedWarmup)
	if measured != 6*time.Second {
		t.Fatalf("window=%v want 6s", measured)
	}
	if avg < 97 || avg > 99 {
		t.Fatalf("avg=%f want ≈97.9", avg)
	}
	if peak < 167 || peak > 169 {
		t.Fatalf("peak=%f want ≈167.8（中段 1 秒突发）", peak)
	}
	if a, _, _ := speedReadingsFull(samples[:2], speedWarmup); a != 0 {
		t.Fatalf("样本不足应给 0，got %f", a)
	}
}

// TestSpeedCoreFakeServer：本地假源站跑通 延迟→下行→上行 整条链路，
// 对端 IP/协议要落到结果里；秒断源站必须报错，不许演"成功"。
func TestSpeedCoreFakeServer(t *testing.T) {
	t.Setenv("GUIXU_DATA_ROOT", t.TempDir())
	var gotPost atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			gotPost.Add(1)
			n, _ := io.Copy(io.Discard, r.Body) // 收干净，别掐连接
			w.Write([]byte{byte(n % 256)})
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		buf := make([]byte, 64<<10)
		for range 16 { // 每 GET 1 MiB
			if _, err := w.Write(buf); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	out, err := speedCore{}.run(context.Background(), speedOpts{
		Custom: srv.URL, Up: true, Timeout: 20 * time.Second,
	}, nil)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if out.AvgMbps <= 0 || len(out.Pings) != 3 || out.Bytes <= 0 {
		t.Fatalf("下行不成话：%+v", out)
	}
	if gotPost.Load() == 0 || out.UpAvgMbps <= 0 || out.UpBytes <= 0 {
		t.Fatalf("上行腿没跑起来：posts=%d %+v", gotPost.Load(), out)
	}
	if !strings.HasPrefix(out.PeerIP, "127.0.0.1:") {
		t.Fatalf("对端 IP 没落账：%q", out.PeerIP)
	}
	if !strings.HasPrefix(out.LocalEP, "127.0.0.1:") || out.Proto == "" {
		t.Fatalf("本地套接字/协议没落账：%q %q", out.LocalEP, out.Proto)
	}
	if !strings.Contains(out.copyText(), "下") || !strings.Contains(out.copyText(), "上") {
		t.Fatalf("复制文本缺腿：%s", out.copyText())
	}
	if filepath.Base(filepath.Dir(speedHistoryPath())) != "state" {
		t.Fatalf("历史路径没落在 state 下：%s", speedHistoryPath())
	}
	appendSpeedHistory(out)
	h := loadSpeedHistory()
	if len(h) != 1 || h[0].Host == "" || h[0].Up <= 0 || h[0].PeerIP == "" {
		t.Fatalf("历史写读不成环（含上行/对端字段）：%+v", h)
	}

	// 只测下行：上行腿不跑。
	onlyDown, err := speedCore{}.run(context.Background(), speedOpts{
		Custom: srv.URL, Up: false, Timeout: 12 * time.Second,
	}, nil)
	if err != nil {
		t.Fatalf("run down-only: %v", err)
	}
	if onlyDown.UpAvgMbps != 0 || onlyDown.UpBytes != 0 {
		t.Fatalf("SkipUp 还跑了上行：%+v", onlyDown)
	}

	// 上行腿坏（POST 被掐）：下行数字照给，UpErr 如实标注。
	half := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			hj, _ := w.(http.Hijacker)
			conn, _, err := hj.Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		buf := make([]byte, 64<<10)
		for range 16 {
			if _, err := w.Write(buf); err != nil {
				return
			}
		}
	}))
	defer half.Close()
	part, err := speedCore{}.run(context.Background(), speedOpts{
		Custom: half.URL, Up: true, Timeout: 20 * time.Second,
	}, nil)
	if err != nil {
		t.Fatalf("run half-broken: %v", err)
	}
	if part.AvgMbps <= 0 {
		t.Fatalf("下行腿成功却丢了结果：%+v", part)
	}
	if part.UpErr == "" || part.UpAvgMbps != 0 {
		t.Fatalf("上行腿失败没如实标注：UpErr=%q Up=%f", part.UpErr, part.UpAvgMbps)
	}
}

// TestSpeedURLs：默认/自定义/坏输入的解析面（现在给 下/上/延迟 三个 URL）。
func TestSpeedURLs(t *testing.T) {
	if down, up, ping, host, err := speedURLs(""); err != nil || host != "speed.cloudflare.com" ||
		down == "" || up == "" || ping == "" {
		t.Fatalf("默认端点：%q %q %q %q %v", down, up, ping, host, err)
	}
	if down, up, _, host, err := speedURLs("http://127.0.0.1:9/x.bin"); err != nil ||
		host != "127.0.0.1:9" || down != up || down == "" {
		t.Fatalf("自定义（上行走同源 POST）：%q %q %v", down, up, err)
	}
	if _, _, _, _, err := speedURLs("ftp://nope"); err == nil {
		t.Fatal("非 http(s) 必须拒")
	}
	if _, _, _, _, err := speedURLs("://bad"); err == nil {
		t.Fatal("烂 URL 必须拒")
	}
}

// TestProbeSiteLatency：本地假站点三条路——正常回毫秒、4xx 报状态码、连不通报错。
// 超时给 10 秒：全量并行时回环可能被负载饿住，赌 3 秒是测试的 flake 源。
func TestProbeSiteLatency(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hi"))
	}))
	defer ok.Close()
	if _, err := probeSiteLatency(context.Background(), ok.URL, false, 10*time.Second); err != nil {
		t.Fatalf("正常站点：%v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer bad.Close()
	if _, err := probeSiteLatency(context.Background(), bad.URL, false, 10*time.Second); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("4xx 必须报状态码：%v", err)
	}
	if _, err := probeSiteLatency(context.Background(), "http://127.0.0.1:1/", false, 2*time.Second); err == nil {
		t.Fatal("连不通必须报错")
	}
}

func TestLiveCounterCounts(t *testing.T) {
	var n atomic.Int64
	src := []byte("0123456789")
	w := liveCounter{&n}
	if _, err := io.Copy(w, io.NewSectionReader(strings.NewReader(string(src)), 0, int64(len(src)))); err != nil {
		t.Fatal(err)
	}
	if n.Load() != int64(len(src)) {
		t.Fatalf("计数=%d want %d", n.Load(), len(src))
	}
}

// TestGaugeMath：分段等距刻度映射（锚点均分、单调、封顶、NaN 归零）；
// 图标层数随读数变化；sparkline 网格/面积/峰值点层数。
func TestGaugeMath(t *testing.T) {
	if gaugeFrac(0) != 0 || gaugeFrac(-5) != 0 {
		t.Fatal("零/负必须钉起点")
	}
	segs := float64(len(gaugeLabelVals) - 1)
	for i, v := range gaugeLabelVals { // Mbps 锚点等距。
		if got := gaugeFrac(v); math.Abs(got-float64(i)/segs) > 1e-9 {
			t.Fatalf("锚点 %v 应落在 %d/%d，got %f", v, i, int(segs), got)
		}
	}
	if !(gaugeFrac(100) < gaugeFrac(150) && gaugeFrac(150) < gaugeFrac(300) && gaugeFrac(300) < gaugeFrac(500)) {
		t.Fatal("映射必须单调")
	}
	if gaugeFrac(1000) != 1 || gaugeFrac(5000) != 1 {
		t.Fatal("封顶失效")
	}
	if gaugeFrac(math.NaN()) != 0 {
		t.Fatal("NaN 必须归 0")
	}
	zero := gaugeIcon(0, gfx.Color{}, gfx.Color{}, gfx.Color{})
	ten := gaugeIcon(120, gfx.Color{}, gfx.Color{}, gfx.Color{})
	if len(zero.Layers) >= len(ten.Layers) {
		t.Fatal("有读数时应多出进度弧与白点层")
	}
	if zero.ViewBox != 200 {
		t.Fatalf("viewBox 不对：%v", zero.ViewBox)
	}
	// sparkline：网格 6 + 面积 1 + 峰值点 1；低于归一下限也要标对峰值。
	sp := sparkIcon([]float64{2, 5, 3}, gfx.Color{}, gfx.Color{})
	if len(sp.Layers) != 8 {
		t.Fatalf("spark 层数=%d want 8（网格6+面积+峰值点）", len(sp.Layers))
	}
	if len(sparkIcon([]float64{1}, gfx.Color{}, gfx.Color{}).Layers) != 0 {
		t.Fatal("单点不该画假曲线")
	}
}
