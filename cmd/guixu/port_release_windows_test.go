package main

import (
	"bufio"
	"context"
	"fmt"
	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"guixu/internal/platform/windows/procguard"
)

func TestReleaseFixture(t *testing.T) {
	if os.Getenv("GUIXU_PORT_RELEASE_FIXTURE") != "1" {
		return
	}
	tcp, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println(tcp.Addr().(*net.TCPAddr).Port, udp.LocalAddr().(*net.UDPAddr).Port)
	stdin := bufio.NewScanner(os.Stdin)
	if stdin.Scan() {
		tcp.Close()
		fmt.Println("closed")
	}
	stdin.Scan()
	udp.Close()
}

func TestReleaseOwnFixture(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReleaseFixture$")
	cmd.Env = append(os.Environ(), "GUIXU_PORT_RELEASE_FIXTURE=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	in := bufio.NewReader(stdout)
	var tcp, udp uint16
	if _, err = fmt.Fscanln(in, &tcp, &udp); err != nil {
		t.Fatal(err)
	}
	find := func(port uint16, proto string, actual uint16) releaseRow {
		t.Helper()
		rows, err := releaseQuery(port)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.pid == uint32(cmd.Process.Pid) && r.protocol == proto && r.local.Port() == actual {
				if r.denied != "" {
					t.Fatal(r.denied)
				}
				return r
			}
		}
		t.Fatalf("missing %s fixture endpoint", proto)
		return releaseRow{}
	}
	rt := find(tcp, "TCP", tcp)
	ru := find(udp, "UDP", udp)
	find(0, "TCP", tcp)
	find(0, "UDP", udp)
	for _, mutate := range []func(*releaseRow){func(r *releaseRow) { r.id.Created++ }, func(r *releaseRow) { r.id.Path += ".stale" }} {
		stale := rt
		mutate(&stale)
		if releaseConfirmed(stale) == nil {
			t.Fatal("accepted changed fingerprint")
		}
	}
	fmt.Fprintln(stdin, "close")
	s, err := in.ReadString('\n')
	if err != nil || strings.TrimSpace(s) != "closed" {
		t.Fatal(s, err)
	}
	if releaseConfirmed(rt) == nil {
		t.Fatal("accepted released endpoint")
	}
	if err := releaseConfirmed(ru); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil || ctx.Err() != nil {
		t.Fatalf("expected fixture termination: %v", err)
	}
}

func TestReleaseReadOnlySelf(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := releaseQuery(uint16(l.Addr().(*net.TCPAddr).Port))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.pid == uint32(os.Getpid()) {
			if r.denied == "" {
				t.Fatal("own process not protected")
			}
			return
		}
	}
	t.Fatal("missing self endpoint")
}

func TestReleaseFrame(t *testing.T) {
	inv := new(app.Invalidator)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: newPortReleaseView(inv, nil)})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 520, Height: 640}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		f := d.Snapshot()
		var words []string
		for _, l := range f.Labels {
			words = append(words, l.Value)
		}
		for _, h := range f.Hits {
			words = append(words, h.Label)
		}
		text := strings.Join(words, " ")
		if strings.Contains(text, "查询端口") && strings.Contains(text, "当前活跃监听端口") && strings.Contains(text, " 条") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("查询和监听列表未就绪")
		}
		time.Sleep(time.Millisecond * 10)
	}
}

// TestReleaseSkipConfirmWhenPrefOff 验证 AskBeforeKill 接线的两档：
// 照问（nil = 默认安全档）→ 弹二次确认；不再询问 → 直接终止且如实报结果。
func TestReleaseSkipConfirmWhenPrefOff(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReleaseFixture$")
	cmd.Env = append(os.Environ(), "GUIXU_PORT_RELEASE_FIXTURE=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	in := bufio.NewReader(stdout)
	var tcp, udp uint16
	if _, err = fmt.Fscanln(in, &tcp, &udp); err != nil {
		t.Fatal(err)
	}
	var target releaseRow
	found := false
	for _, r := range mustRows(t, udp) {
		if r.pid == uint32(cmd.Process.Pid) && r.protocol == "UDP" && r.local.Port() == udp && r.denied == "" {
			target, found = r, true
		}
	}
	if !found {
		t.Fatal("missing killable UDP endpoint of fixture")
	}
	query := func(uint16) ([]releaseRow, error) { return []releaseRow{target}, nil }

	// 第一档：不注入偏好（nil）——确认闸必须还在，点击只弹确认不杀进程。
	inv := new(app.Invalidator)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: portReleaseView(inv, query, nil)})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 520, Height: 640}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if !waitForLabel(t, d, "结束进程…") {
		t.Fatal("release button never appeared")
	}
	clickHit(t, d, "结束进程…")
	if !waitForLabel(t, d, "确认终止进程并释放端口？") {
		t.Fatal("默认档（照问）必须弹二次确认")
	}
	if cmd.ProcessState != nil {
		t.Fatal("确认闸未点，进程不得终止")
	}
	clickHit(t, d, "取消")

	// 第二档：机主勾过「不再询问」——点击直接执行，结果如实回写。
	inv2 := new(app.Invalidator)
	p2 := ui.NewPage(ui.PageConfig{Invalidator: inv2, View: portReleaseView(inv2, query, func() bool { return false })})
	s2, err := headless.Open(ui.Configure(p2, app.Config{Width: 520, Height: 640}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	d2 := s2.Driver()
	if !waitForLabel(t, d2, "已按设置跳过终止确认") {
		t.Fatal("跳过确认档必须在页面上如实声明")
	}
	if !waitForLabel(t, d2, "结束进程…") {
		t.Fatal("release button never appeared")
	}
	clickHit(t, d2, "结束进程…")
	if !waitForLabel(t, d2, "已发送终止请求") {
		t.Fatal("直接执行档未如实报终止结果")
	}
	if err := cmd.Wait(); err == nil || ctx.Err() != nil {
		t.Fatalf("expected fixture termination: %v", err)
	}
}

// TestReleaseSortAndCounts 覆盖「可结束排最前」与分类计数口径：
// 组内保持原端口序；UDP 与 TCP LISTEN 计监听，其余 TCP 连接态计使用中。
func TestReleaseSortAndCounts(t *testing.T) {
	rows := []releaseRow{
		{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:53"), state: 2, pid: 4}, denied: "系统关键进程，永久拒杀"},
		{releaseEndpoint: releaseEndpoint{protocol: "UDP", local: netip.MustParseAddrPort("0.0.0.0:5355"), pid: 6}},
		{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:445"), state: 2, pid: 4}, denied: "系统关键进程，永久拒杀"},
		{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:8080"), state: 5, pid: 7}, id: procguard.Identity{Path: `C:\dev\app.exe`}},
	}
	sortReleasableFirst(rows)
	if rows[0].pid != 6 || rows[1].pid != 7 {
		t.Fatalf("可释放的记录没有排到最前：%d %d", rows[0].pid, rows[1].pid)
	}
	if rows[2].local.Port() != 53 || rows[3].local.Port() != 445 {
		t.Fatal("只读组内丢失原有端口序")
	}
	if st := countRelease(rows); st != (releaseCounts{total: 4, free: 2, readOnly: 2, listen: 3, active: 1}) {
		t.Fatalf("分类计数不符：%+v", st)
	}
}

// TestReleaseListOrderAndStats 无头验证页面：可结束的进程排在只读记录上方，
// 统计条按当前结果如实计数。
func TestReleaseListOrderAndStats(t *testing.T) {
	rows := []releaseRow{
		{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:53"), state: 2, pid: 4}, denied: "系统关键进程，永久拒杀"},
		{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:8080"), state: 2, pid: 4242}, id: procguard.Identity{Path: `C:\dev\app.exe`}},
		{releaseEndpoint: releaseEndpoint{protocol: "TCP", local: netip.MustParseAddrPort("127.0.0.1:3389"), state: 5, pid: 4}, denied: "系统关键进程，永久拒杀"},
	}
	query := func(uint16) ([]releaseRow, error) { return rows, nil }
	inv := new(app.Invalidator)
	p := ui.NewPage(ui.PageConfig{Invalidator: inv, View: portReleaseView(inv, query, nil)})
	s, err := headless.Open(ui.Configure(p, app.Config{Width: 520, Height: 1000}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.Driver()
	if !waitForLabel(t, d, "可释放 1") {
		t.Fatal("统计条缺少可释放计数")
	}
	for _, want := range []string{"只读 2", "监听 2", "使用中 1"} {
		if !waitForLabel(t, d, want) {
			t.Fatalf("统计条缺少：%s", want)
		}
	}
	killY, readY := float32(-1), float32(-1)
	for _, h := range d.Snapshot().Hits {
		if h.Label == "结束进程…" {
			killY = h.Bounds.Y
		}
	}
	for _, l := range d.Snapshot().Labels {
		if l.Value == "只读" && (readY < 0 || l.Bounds.Y < readY) {
			readY = l.Bounds.Y
		}
	}
	if killY < 0 || readY < 0 || killY >= readY {
		t.Fatalf("可结束的进程没有排在只读记录上方：结束进程 y=%v，首个只读 y=%v", killY, readY)
	}
}

func mustRows(t *testing.T, port uint16) []releaseRow {
	t.Helper()
	rows, err := releaseQuery(port)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func clickHit(t *testing.T, d *app.Driver, label string) {
	t.Helper()
	if !waitForLabel(t, d, label) {
		t.Fatalf("没有可点目标：%s", label)
	}
	for _, h := range d.Snapshot().Hits {
		if h.Label == label {
			if err := d.Click(h.Bounds.X+h.Bounds.Width/2, h.Bounds.Y+h.Bounds.Height/2); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("命中区缺少：%s", label)
}

func waitForLabel(t *testing.T, d *app.Driver, want string) bool {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := d.Paint(); err != nil {
			t.Fatal(err)
		}
		for _, h := range d.Snapshot().Hits {
			if h.Label == want {
				return true
			}
		}
		for _, l := range d.Snapshot().Labels {
			if strings.Contains(l.Value, want) {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}
