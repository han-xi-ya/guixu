package windows

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// 这些夹具全部**不连真实外部目标**：开放判定用本机监听端口，
// 超时/并发/地址拼写走注入的假拨号器（验收红线）。

func TestPortscanParsePortsValid(t *testing.T) {
	cases := []struct {
		raw  string
		want []int
	}{
		{"80,443", []int{80, 443}},
		{"443,80,443", []int{80, 443}},                           // 去重
		{" 80 , 8000-8002 ", []int{80, 8000, 8001, 8002}},        // 容忍空白
		{"8005-8000", []int{8000, 8001, 8002, 8003, 8004, 8005}}, // 区间反写等同正写
		{"1-3,2,5", []int{1, 2, 3, 5}},                           // 区间与散点交叠去重
		{"80,,443", []int{80, 443}},                              // 空片段跳过（旧实现同口径）
	}
	for _, c := range cases {
		got, err := ParsePorts(c.raw)
		if err != nil {
			t.Fatalf("ParsePorts(%q) 报错: %v", c.raw, err)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("ParsePorts(%q) = %v，期望 %v", c.raw, got, c.want)
		}
	}
}

func TestPortscanParsePortsErrors(t *testing.T) {
	for _, raw := range []string{
		"", " , ", "0", "65536", "80-70000", "-1",
		"http", "80,abc", "1-2-3", "80,0",
	} {
		if _, err := ParsePorts(raw); err == nil {
			t.Errorf("ParsePorts(%q) 应当报错，却返回了成功", raw)
		}
	}
}

func TestPortscanPresetsParseAndBounds(t *testing.T) {
	groups := PortPresets()
	if len(groups) == 0 {
		t.Fatal("预设分组为空")
	}
	names := map[string]bool{}
	for _, g := range groups {
		if g.Name == "" || g.Ports == "" || names[g.Name] {
			t.Fatalf("预设分组命名异常: %+v", g)
		}
		names[g.Name] = true
		ports, err := ParsePorts(g.Ports)
		if err != nil {
			t.Fatalf("预设 %q 的端口表达式解析失败: %v", g.Name, err)
		}
		if !slices.IsSorted(ports) {
			t.Errorf("预设 %q 解析结果未升序", g.Name)
		}
	}
	if got, _ := ParsePorts("1-65535"); len(got) != 65535 {
		t.Errorf("全量预设应覆盖 65535 个端口，实际 %d", len(got))
	}
	web, err := ParsePorts(groups[0].Ports)
	if err != nil || len(web) != 11 {
		t.Errorf("Web 预设端口数异常: %d 个, err=%v", len(web), err)
	}
}

func TestPortscanServiceName(t *testing.T) {
	for port, want := range map[int]string{22: "ssh", 3389: "ms-wbt-server(rdp)", 6379: "redis"} {
		if got := ServiceName(port); got != want {
			t.Errorf("ServiceName(%d) = %q，期望 %q", port, got, want)
		}
	}
	if got := ServiceName(54321); got != "" {
		t.Errorf("未知端口应给空串，实际 %q", got)
	}
}

func TestPortscanClassifyDialError(t *testing.T) {
	refused, err := classifyDialError(fmt.Errorf("dial: %w", syscall.ECONNREFUSED))
	if refused != PortClosed || err == "" {
		t.Errorf("ECONNREFUSED 应判 closed 并带说明: %q %q", refused, err)
	}
	timed, _ := classifyDialError(context.DeadlineExceeded)
	if timed != PortTimeout {
		t.Errorf("DeadlineExceeded 应判 timeout，实际 %q", timed)
	}
	etimed, _ := classifyDialError(syscall.ETIMEDOUT)
	if etimed != PortTimeout {
		t.Errorf("ETIMEDOUT 应判 timeout，实际 %q", etimed)
	}
	other, note := classifyDialError(errors.New("boom"))
	if other != PortFailed || !strings.Contains(note, "boom") {
		t.Errorf("其它错误应如实归 failed 并带原文: %q %q", other, note)
	}
}

func TestPortscanScanRejectsBadInput(t *testing.T) {
	ctx := context.Background()
	if _, err := Scan(ctx, " ", []int{80}, ScanOptions{}, nil); err == nil {
		t.Error("空目标应报错")
	}
	if _, err := Scan(ctx, "1.2.3.4/24", []int{80}, ScanOptions{}, nil); err == nil {
		t.Error("带掩码的网段不是单个目标，应报错")
	}
	if _, err := Scan(ctx, "127.0.0.1", nil, ScanOptions{}, nil); err == nil {
		t.Error("空端口列表应报错")
	}
}

func TestPortscanScanLocalListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机无法起监听: %v", err)
	}
	defer ln.Close()
	_, opened, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	openPort := 0
	if _, err := fmt.Sscanf(opened, "%d", &openPort); err != nil {
		t.Fatal(err)
	}
	// candidate 是监听口的下一个端口，loopback 上典型结果是 ECONNREFUSED
	//（closed）；本判据只钉死"监听口必须列为开放"这一条事实，
	// 不拿邻居口的偶然占用状态做文章。
	candidate := openPort + 1
	ports := []int{openPort, candidate, openPort, candidate} // 含重复，考验去重
	sum, err := Scan(context.Background(), "127.0.0.1", ports, ScanOptions{Timeout: 2 * time.Second}, nil)
	if err != nil {
		t.Fatalf("本机扫描报错: %v", err)
	}
	if sum.Total != 2 || sum.Scanned != 2 {
		t.Errorf("去重后应探 2 个端口: total=%d scanned=%d", sum.Total, sum.Scanned)
	}
	var found *PortResult
	for i, r := range sum.Open {
		if r.Port == openPort {
			found = &sum.Open[i]
		}
	}
	if found == nil {
		t.Fatalf("监听口未列为开放: %+v", sum.Open)
	}
	if found.Status != PortOpen {
		t.Errorf("监听口状态应为 open: %+v", *found)
	}
	if sum.Target != "127.0.0.1" || sum.Elapsed <= 0 {
		t.Errorf("汇总事实异常: %+v", sum)
	}
}

func TestPortscanScanOpenGetsServiceName(t *testing.T) {
	// 注入假拨号器：凡是被拨的都握手成功，验证 open 档会按端口查服务名表。
	opts := ScanOptions{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return fakeConn{}, nil
	}}
	sum, err := Scan(context.Background(), "127.0.0.1", []int{22, 54321}, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Open) != 2 {
		t.Fatalf("注入拨号应全开: %+v", sum.Open)
	}
	if sum.Open[0].Service != "ssh" {
		t.Errorf("22 端口应标注 ssh: %+v", sum.Open[0])
	}
	if sum.Open[1].Service != "" {
		t.Errorf("未知端口服务名应为空: %+v", sum.Open[1])
	}
}

func TestPortscanScanFormatsAddressesAndHostOnlyTarget(t *testing.T) {
	var mu sync.Mutex
	var addrs []string
	opts := ScanOptions{Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		mu.Lock()
		addrs = append(addrs, network+" "+address)
		mu.Unlock()
		return nil, fmt.Errorf("dial %s: %w", address, syscall.ECONNREFUSED)
	}}
	// IPv6 字面量必须被 JoinHostPort 括起来，否则地址有歧义。
	sum, err := Scan(context.Background(), "::1", []int{80, 443}, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := slices.Clone(addrs)
	mu.Unlock()
	if len(got) != 2 || !slices.Contains(got, "tcp [::1]:80") || !slices.Contains(got, "tcp [::1]:443") {
		t.Errorf("拨号地址拼装异常: %v", got)
	}
	if len(sum.Open) != 0 || sum.Scanned != 2 {
		t.Errorf("全拒绝应零开放且计满 2: %+v", sum)
	}
}

func TestPortscanScanPerPortTimeout(t *testing.T) {
	// 注入拨号器：阻塞到该端口的子 ctx 到期才失败——考验"单端口超时"
	// 独立生效（父 ctx 不过期，不许把子超时误报成取消）。
	opts := ScanOptions{
		Concurrency: 3,
		Timeout:     80 * time.Millisecond,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	start := time.Now()
	sum, err := Scan(context.Background(), "203.0.113.9", []int{1, 2, 3, 4, 5, 6}, opts, nil)
	if err != nil {
		t.Fatalf("父 ctx 未到期，Scan 不该报错: %v", err)
	}
	if sum.Scanned != 6 || len(sum.Open) != 0 {
		t.Fatalf("6 个端口应全部超时计账: %+v", sum)
	}
	// 并发 3 跑 6 个 80ms 超时口：两批串行，墙钟约 160ms；
	// 若超时根本没接上，每口瞬间失败，远快于此下界。
	if el := time.Since(start); el < 140*time.Millisecond {
		t.Errorf("耗时 %.1fms 过短，疑似单端口超时未生效", el.Seconds()*1000)
	}
}

func TestPortscanScanConcurrencyBounds(t *testing.T) {
	var live, peak atomic.Int32
	opts := ScanOptions{
		Concurrency: 7,
		Timeout:     5 * time.Second,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			n := live.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(15 * time.Millisecond)
			live.Add(-1)
			return fakeConn{}, nil
		},
	}
	ports := make([]int, 60)
	for i := range ports {
		ports[i] = 10000 + i
	}
	sum, err := Scan(context.Background(), "203.0.113.9", ports, opts, nil)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Scanned != 60 || len(sum.Open) != 60 {
		t.Fatalf("60 个注入成功口应全开: %+v", sum)
	}
	if p := peak.Load(); p > 7 {
		t.Errorf("并发 7 却被突破: 峰值 %d", p)
	}
	if p := peak.Load(); p < 2 {
		t.Errorf("峰值并发 %d，没有真正并行", p)
	}
	// 超上限的并发值夹到 PortScanMaxConcurrency：这里以"端口数"为实际闸，
	// 2 个端口最多 2 路在飞。
	peak.Store(0)
	if _, err := Scan(context.Background(), "203.0.113.9", []int{80, 443},
		ScanOptions{Concurrency: 999999, Timeout: time.Second, Dial: opts.Dial}, nil); err != nil {
		t.Fatal(err)
	}
	if p := peak.Load(); p > 2 {
		t.Errorf("worker 数应被端口总数封顶: 峰值 %d", p)
	}
}

func TestPortscanScanCancelDropsInflight(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	firstDone := make(chan PortResult, 1)
	opts := ScanOptions{
		Concurrency: 2,
		Timeout:     30 * time.Second,
		Dial: func(dctx context.Context, network, address string) (net.Conn, error) {
			if strings.HasSuffix(address, ":81") {
				return fakeConn{}, nil // worker1 秒回，触发取消
			}
			<-dctx.Done() // worker2 与后续 worker 挂在探测里
			return nil, dctx.Err()
		},
	}
	ports := []int{81, 82, 83, 84, 85, 86}
	go func() {
		if r := <-firstDone; r.Status != PortOpen {
			t.Errorf("首个结果应为 open: %+v", r)
		}
		cancel()
	}()
	sum, err := Scan(ctx, "203.0.113.9", ports, opts, func(r PortResult) {
		select {
		case firstDone <- r:
		default:
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应返回 context.Canceled，实际 %v", err)
	}
	if sum.Total != 6 {
		t.Errorf("Total 应记录划定的 6 个端口: %d", sum.Total)
	}
	if sum.Scanned >= 6 || sum.Scanned < 1 {
		t.Errorf("被取消挂起的探测不该计入 Scanned，也不该把已探的丢掉: %d", sum.Scanned)
	}
	// B4 口径：无开放端口时按『有/无』两档判——nil 即"无"，不许当成缺字段报错。
	for _, r := range sum.Open {
		if r.Status != PortOpen {
			t.Errorf("Open 里混入非开放结果: %+v", r)
		}
	}
}

// fakeConn 是只满足 net.Conn 接口的注入用假连接（测试夹具，不碰真实网络）；
// Scan 在探测路径上只调用 Close。
type fakeConn struct{ net.Conn }

func (fakeConn) Close() error { return nil }
