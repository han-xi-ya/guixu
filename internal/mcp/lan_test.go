package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

// mcpCallReq 造一个带参数的工具调用请求（handler 表测共用）。
func mcpCallReq(args map[string]any) mcp.CallToolRequest {
	r := mcp.CallToolRequest{}
	r.Params.Arguments = args
	return r
}

// fakeLAN 是 lanBackend 的假件：注入"邻居表"（哪些地址有 MAC）与主机名表。
type fakeLAN struct {
	links []scanLink
	macs  map[string]string // ip 字符串 → MAC
	names map[string]string // ip 字符串 → 主机名
	err   error             // 非 nil 则 Links 失败
	hold  chan struct{}     // 非 nil 则 Probe 阻塞到关闭（演 deadline）
}

func (f *fakeLAN) Links() ([]scanLink, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.links, nil
}

func (f *fakeLAN) Probe(ctx context.Context, l scanLink, ip netip.Addr) string {
	if f.hold != nil {
		select {
		case <-f.hold:
		case <-ctx.Done():
		}
		return ""
	}
	return f.macs[ip.String()]
}

func (f *fakeLAN) Name(_ context.Context, ip netip.Addr) string {
	return f.names[ip.String()]
}

func mustAddr(t *testing.T, s string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(s)
	if err != nil {
		t.Fatalf("假数据里地址 %q 不合法：%v", s, err)
	}
	return a
}

func mustPrefix(t *testing.T, s string) netip.Prefix {
	t.Helper()
	p, err := netip.ParsePrefix(s)
	if err != nil {
		t.Fatalf("假数据里网段 %q 不合法：%v", s, err)
	}
	return p
}

func TestScanLAN(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		links    []scanLink
		macs     map[string]string
		names    map[string]string
		filter   string
		limit    int
		block    bool
		linksErr error
		wantErr  string
		check    func(t *testing.T, p resultPayload)
	}{
		{
			name:  "有界扫到在线邻居并带上主机名与链路",
			links: []scanLink{{Name: "WLAN", LUID: 1, Local: mustAddr(t, "192.168.1.100"), Subnet: mustPrefix(t, "192.168.1.0/24")}},
			macs:  map[string]string{"192.168.1.1": "aa:bb:cc:dd:ee:01", "192.168.1.100": "ignored-local"},
			names: map[string]string{"192.168.1.1": "gateway.local"},
			check: func(t *testing.T, p resultPayload) {
				devs, ok := p["devices"].([]lanDevice)
				if !ok || len(devs) != 1 {
					t.Fatalf("devices 不对：%v", p["devices"])
				}
				if devs[0].IP != "192.168.1.1" || devs[0].MAC != "aa:bb:cc:dd:ee:01" ||
					devs[0].Name != "gateway.local" || devs[0].Link != "WLAN" {
					t.Errorf("设备明细不对：%+v", devs[0])
				}
				if p["truncated"] != false || p["count"] != 1 {
					t.Errorf("扫完了还标 truncated/count：%v/%v", p["truncated"], p["count"])
				}
				if p["scanned"] != 253 {
					t.Errorf("/24 应探 253 个地址（除本机与网络/广播），got %v", p["scanned"])
				}
			},
		},
		{
			name:  "limit 截断如实标 truncated",
			links: []scanLink{{Name: "Ethernet", LUID: 2, Local: mustAddr(t, "10.0.0.5"), Subnet: mustPrefix(t, "10.0.0.0/24")}},
			limit: 10,
			check: func(t *testing.T, p resultPayload) {
				if p["truncated"] != true || p["scanned"] != 10 {
					t.Errorf("截断语义不对：scanned=%v truncated=%v", p["scanned"], p["truncated"])
				}
			},
		},
		{
			name:   "link 过滤不中给空结果加说明",
			links:  []scanLink{{Name: "WLAN", LUID: 1, Local: mustAddr(t, "192.168.1.2"), Subnet: mustPrefix(t, "192.168.1.0/24")}},
			filter: "nonexistent-nic",
			check: func(t *testing.T, p resultPayload) {
				note, _ := p["note"].(string)
				if !strings.Contains(note, "没有匹配") {
					t.Errorf("期望说明没匹配网段，got %q", note)
				}
				if p["scanned"] != 0 {
					t.Errorf("过滤不中不许探测任何地址，got %v", p["scanned"])
				}
			},
		},
		{
			name:     "网段枚举失败如实报错",
			linksErr: errors.New("iphlpapi 不可用"),
			wantErr:  "iphlpapi 不可用",
		},
		{
			name:  "上下文到点收手：没扫完必须标 truncated",
			links: []scanLink{{Name: "WLAN", LUID: 1, Local: mustAddr(t, "192.168.7.7"), Subnet: mustPrefix(t, "192.168.7.0/24")}},
			block: true,
			check: func(t *testing.T, p resultPayload) {
				if p["truncated"] != true {
					t.Errorf("被中断的一轮不许装作扫完：%v", p["truncated"])
				}
				if n, ok := p["count"].(int); ok && n > 0 {
					t.Errorf("假件全阻塞，不该有设备出场：%v", p["devices"])
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeLAN{links: tc.links, macs: tc.macs, names: tc.names, err: tc.linksErr}
			ctx := context.Background()
			if tc.block {
				fake.hold = make(chan struct{})
				deadline, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
				defer cancel()
				ctx = deadline
				t.Cleanup(func() { close(fake.hold) })
			}
			p, err := scanLAN(ctx, fake, tc.filter, tc.limit)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("期望错误包含 %q，got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("scanLAN 失败：%v", err)
			}
			tc.check(t, p)
		})
	}
}

func TestProbeOrderGatewayFirst(t *testing.T) {
	t.Parallel()
	local := mustAddr(t, "192.168.1.100")
	var targets []netip.Addr
	for _, s := range []string{"192.168.1.2", "192.168.1.1", "192.168.1.99", "192.168.1.200", "192.168.1.150"} {
		targets = append(targets, mustAddr(t, s))
	}
	order := probeOrder(local, targets)
	if order[0].String() != "192.168.1.1" {
		t.Errorf("网关 .1 必须排最前，got %v", order[0])
	}
	if order[1].String() != "192.168.1.99" {
		t.Errorf("离本机最近的 .99 应排第二，got %v", order[1])
	}
}

func TestLanSubnetCappedTo24(t *testing.T) {
	t.Parallel()
	p, ok := lanSubnet(mustAddr(t, "172.16.5.5"), 16)
	if !ok || p.Bits() != 24 || p.String() != "172.16.5.0/24" {
		t.Errorf("/16 直连段也要收口到 /24，got %v %v", p, ok)
	}
	if _, ok := lanSubnet(mustAddr(t, "8.8.8.8"), 24); ok {
		t.Error("非私有地址不许成为扫描目标")
	}
}

func TestLanScanHandlerFakeNeighbors(t *testing.T) {
	t.Parallel()
	fake := &fakeLAN{
		links: []scanLink{{Name: "WLAN", LUID: 1, Local: mustAddr(t, "192.168.1.10"), Subnet: mustPrefix(t, "192.168.1.0/24")}},
		macs:  map[string]string{"192.168.1.1": "02:00:00:00:00:01"},
	}
	h := lanScanHandler(fake)
	res, err := h(t.Context(), mcpCallReq(map[string]any{"limit": float64(30)}))
	if err != nil {
		t.Fatalf("handler 返回错误：%v", err)
	}
	text, err := resultText(res)
	if err != nil {
		t.Fatalf("期望成功结果：%v", err)
	}
	var out struct {
		Scanned   int  `json:"scanned"`
		Truncated bool `json:"truncated"`
		Devices   []struct {
			IP string `json:"ip"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("结果不是合法 JSON：%v", err)
	}
	if out.Scanned != 30 || !out.Truncated {
		t.Errorf("limit=30 应扫 30 截断：%+v", out)
	}
	if len(out.Devices) != 1 || out.Devices[0].IP != "192.168.1.1" {
		t.Errorf("假邻居表没起作用：%v", out.Devices)
	}
}

func TestNamesCapped(t *testing.T) {
	t.Parallel()
	// 发现设备超过反查上限时，只有前 lanNameLimit 台拿到主机名。
	link := scanLink{Name: "WLAN", LUID: 1, Local: mustAddr(t, "192.168.9.200"), Subnet: mustPrefix(t, "192.168.9.0/24")}
	macs, names := map[string]string{}, map[string]string{}
	for i := 1; i <= lanNameLimit+3; i++ {
		ip := "192.168.9." + strconv.Itoa(i)
		macs[ip] = "02:00:00:00:00:ff"
		names[ip] = "host-" + strconv.Itoa(i)
	}
	fake := &fakeLAN{links: []scanLink{link}, macs: macs, names: names}
	p, err := scanLAN(t.Context(), fake, "", 254)
	if err != nil {
		t.Fatalf("scanLAN 失败：%v", err)
	}
	devs := p["devices"].([]lanDevice)
	if len(devs) != lanNameLimit+3 {
		t.Fatalf("设备数不对：%d", len(devs))
	}
	named := 0
	for _, d := range devs {
		if d.Name != "" {
			named++
		}
	}
	if named > lanNameLimit {
		t.Errorf("反查主机名必须限量，got %d 台有名", named)
	}
}
