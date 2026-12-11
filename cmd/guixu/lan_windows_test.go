package main

import (
	"context"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	vivaapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	vivaui "github.com/vivaui/viva/ui"
)

func TestLANScopeFixture(t *testing.T) {
	for _, addr := range []string{"8.8.8.8", "100.64.0.1", "169.254.1.2", "127.0.0.1", "fd00::1"} {
		if _, ok := lanSubnet(netip.MustParseAddr(addr), 16); ok {
			t.Fatalf("accepted %s", addr)
		}
	}
	for _, tc := range []struct {
		ip          string
		bits, count int
		first, last string
	}{
		{"10.4.5.6", 8, 253, "10.4.5.1", "10.4.5.254"},
		{"192.168.1.130", 28, 13, "192.168.1.129", "192.168.1.142"},
		{"172.16.0.0", 31, 1, "172.16.0.1", "172.16.0.1"},
	} {
		ip := netip.MustParseAddr(tc.ip)
		p, ok := lanSubnet(ip, tc.bits)
		if !ok {
			t.Fatal(tc)
		}
		ips := (lanLink{local: ip, subnet: p}).targets()
		if len(ips) != tc.count || ips[0].String() != tc.first || ips[len(ips)-1].String() != tc.last {
			t.Fatalf("%+v: %v", tc, ips)
		}
		for _, v := range ips {
			if v == ip {
				t.Fatal("targeted self")
			}
		}
	}
}

func TestLANProbeOrder(t *testing.T) {
	local := netip.MustParseAddr("192.168.50.90")
	order := lanProbeOrder(local, (lanLink{local: local, subnet: netip.MustParsePrefix("192.168.50.0/24")}).targets())
	if len(order) != 253 || len(order) != len(lanProbeOrder(local, order)) {
		t.Fatalf("reordering changed or dropped targets: %v", order)
	}
	// The gateway and the hosts beside this machine come first, so the live list
	// fills with real devices instead of waiting on the far end of the range.
	want := []string{"192.168.50.1", "192.168.50.89", "192.168.50.91", "192.168.50.88", "192.168.50.92"}
	for i, ip := range want {
		if order[i].String() != ip {
			t.Fatalf("probe %d is %s, want %s (%v)", i, order[i], ip, order[:8])
		}
	}
	seen := map[netip.Addr]bool{}
	for _, ip := range order {
		if seen[ip] {
			t.Fatalf("probed %s twice", ip)
		}
		seen[ip] = true
	}
	if seen[local] {
		t.Fatal("targeted self")
	}
}

func TestLANStopFixture(t *testing.T) {
	ip := netip.MustParseAddr("192.168.5.1")
	l := lanLink{name: "演示网卡", local: ip, subnet: netip.PrefixFrom(ip, 24).Masked()}
	targets := l.targets()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	results := make(chan lanResult, len(targets))
	lanRun(ctx, l, targets, func(_ lanLink, ip netip.Addr) lanResult {
		stop()
		return lanResult{ip: ip, mac: "02:00:00:00:00:01"}
	}, func(r lanResult) { results <- r })
	close(results)
	if len(results) < 1 {
		t.Fatal("stop dropped the in-flight results")
	}
	if len(results) >= len(targets) {
		t.Fatalf("stop did not cut the sweep short: %d of %d", len(results), len(targets))
	}
	if len(results) > lanProbeWorkers {
		t.Fatalf("stop leaked more results than one bounded round: %d > %d", len(results), lanProbeWorkers)
	}
	for r := range results {
		if r.link != l.name {
			t.Fatalf("result for %s lost its adapter: %q", r.ip, r.link)
		}
	}
}

// TestLANRunBoundsConcurrency pins both halves of the probe pool: addresses
// overlap in flight (a serial sweep would take a second per silent address) and
// the number in flight never exceeds the cap.
func TestLANRunBoundsConcurrency(t *testing.T) {
	local := netip.MustParseAddr("10.9.8.1")
	l := lanLink{name: "演示网卡", local: local, subnet: netip.MustParsePrefix("10.9.8.0/24")}
	targets := l.targets()
	var mu sync.Mutex
	inFlight, peak := 0, 0
	var emitted atomic.Int64
	lanRun(context.Background(), l, targets, func(_ lanLink, ip netip.Addr) lanResult {
		mu.Lock()
		inFlight++
		peak = max(peak, inFlight)
		mu.Unlock()
		time.Sleep(2 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		return lanResult{ip: ip}
	}, func(lanResult) { emitted.Add(1) })
	if int(emitted.Load()) != len(targets) {
		t.Fatalf("bounded pool lost probes: %d of %d", emitted.Load(), len(targets))
	}
	if peak > lanProbeWorkers {
		t.Fatalf("unbounded concurrency: %d in flight", peak)
	}
	if peak < 2 {
		t.Fatal("probe pool serialised the sweep")
	}
}

// TestLANLiveDiscoveryCounts is the acceptance for live discovery: while the
// sweep is still blocked on its remaining addresses, a frame already shows the
// addresses counted, the devices found, and their rows.
func TestLANLiveDiscoveryCounts(t *testing.T) {
	local := netip.MustParseAddr("192.168.50.2")
	link := lanLink{name: "演示网卡", local: local, subnet: netip.MustParsePrefix("192.168.50.0/28")}
	links := func() ([]lanLink, error) { return []lanLink{link}, nil }
	// Two addresses answer at once; every other one stays in flight until the
	// test releases it, so the frames checked below are mid-scan by construction.
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	probe := func(_ lanLink, ip netip.Addr) lanResult {
		last := int(ip.As4()[3])
		if last == 1 || last == 3 {
			return lanResult{ip: ip, mac: fmt.Sprintf("02:00:00:00:00:%02X", last), elapsed: 12 * time.Millisecond}
		}
		<-gate
		return lanResult{ip: ip, elapsed: 900 * time.Millisecond}
	}
	inv := new(vivaapp.Invalidator)
	s, err := headless.Open(vivaui.Configure(vivaui.NewPage(vivaui.PageConfig{Invalidator: inv, View: lanProbeView(inv, links, probe)}), vivaapp.Config{Width: 1080, Height: 760}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	words := func() []string {
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		f := d.Snapshot()
		var out []string
		for _, l := range f.Labels {
			out = append(out, l.Value)
		}
		for _, h := range f.Hits {
			out = append(out, h.Label)
		}
		return out
	}
	text := func() string { return strings.Join(words(), "\n") }
	for range 400 {
		if strings.Contains(text(), "开始发现") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	click := func(want string) {
		t.Helper()
		for _, h := range d.Snapshot().Hits {
			if h.Label == want {
				if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatalf("找不到 %s：%s", want, text())
	}
	click("开始发现")

	// Mid-scan: counters, progress and rows are all visible before the last probe
	// returns, and the sweep can still be stopped.
	live := []string{"正在发现 · 已扫描 2 / 13 个地址", "已发现 2 台", "02:00:00:00:00:01", "02:00:00:00:00:03", "停止发现"}
	deadline := time.Now().Add(4 * time.Second)
	for {
		got := text()
		missing := ""
		for _, want := range live {
			if !strings.Contains(got, want) {
				missing = want
				break
			}
		}
		if missing == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("发现中未实时显示 %s：%s", missing, got)
		}
		time.Sleep(time.Millisecond)
	}
	if strings.Contains(text(), "发现完成") {
		t.Fatal("尚未结束的一轮被报为完成")
	}
	seen := 0
	for _, w := range words() {
		if w == "演示网卡" {
			seen++
		}
	}
	if seen < 3 {
		t.Fatalf("结果行未列出网卡：found %d 处网卡名", seen)
	}

	release()
	deadline = time.Now().Add(4 * time.Second)
	for {
		got := text()
		if strings.Contains(got, "发现完成 · 已扫描 13 / 13 个地址") && strings.Contains(got, "已发现 2 台") && !strings.Contains(got, "停止发现") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("一轮结束后计数未收敛：%s", got)
		}
		time.Sleep(time.Millisecond)
	}
	// The same rows have to read as cards when the page is narrow: adapter and
	// response time stay visible without the table columns.
	if err := s.Resize(420, 900); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(4 * time.Second)
	for {
		got := text()
		if strings.Contains(got, "MAC：02:00:00:00:00:01 · 网卡：演示网卡") && strings.Contains(got, "响应耗时 12ms") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("窄屏卡片缺少网卡或耗时：%s", got)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestLANRefreshedSelection(t *testing.T) {
	ip := netip.MustParseAddr("192.168.4.7")
	old := lanLink{name: "fixture", luid: 1, local: ip, subnet: netip.PrefixFrom(ip, 24).Masked()}
	other := old
	other.luid++
	if i, keep := lanRefreshedSelection([]lanLink{other, old}, old); i != 1 || !keep {
		t.Fatal("reordered adapters lost the selected link")
	}
	changed := old
	changed.local = ip.Next()
	for _, links := range [][]lanLink{nil, {other}, {changed}} {
		if i, keep := lanRefreshedSelection(links, old); i != 0 || keep {
			t.Fatalf("stale results retained or wrong fallback for %v", links)
		}
	}
}
