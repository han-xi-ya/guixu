package mcp

import (
	"cmp"
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"guixu/internal/platform/windows/lanneighbor"
)

// 有界探测的面（与 GUI 局域网发现同谱但更收口：无头调用一次就完，无进度通道）。
const (
	// lanProbeLimit 是单次调用的探测地址总上限（跨网卡累计）。
	lanProbeLimit = 254
	// lanProbeWorkers 与 GUI 面的 64 同谱但收小：ResolveIpNetEntry2 是阻塞式
	// 邻接查询，扫描墙钟由并发度决定而非网络快慢（实测注记见
	// cmd/guixu/lan_windows.go；无头面不赶交互体验，32 足够且更安静）。
	lanProbeWorkers = 32
	// lanNameLimit 限制反查主机名的设备数（只查已发现的，整批限时，失败留空）。
	lanNameLimit = 16
	// lanScanBudget 是整轮探测的时限；到点如实报"扫了这些、没扫完"。
	lanScanBudget = 90 * time.Second
	// lanNameBudget 是主机名反查批的时限。
	lanNameBudget = 5 * time.Second
)

// scanLink 是一块直连私有网段。
type scanLink struct {
	Name   string
	LUID   uint64
	Local  netip.Addr
	Subnet netip.Prefix
}

// lanBackend 收口全部出网原语：列网段、单地址邻接探测、反查主机名。
// 真装配走 lanneighbor（Windows 邻接表）；表驱动测试注入假邻居表。
type lanBackend interface {
	Links() ([]scanLink, error)
	Probe(ctx context.Context, l scanLink, ip netip.Addr) string
	Name(ctx context.Context, ip netip.Addr) string
}

// windowsLAN 是真装配：GetAdaptersAddresses 列私有 IPv4 网段，
// ResolveIpNetEntry2 做链路层可达性查询（不改任何设备状态），
// 主机名走系统 DNS 反查，查不到留空。
type windowsLAN struct{}

func (windowsLAN) Links() ([]scanLink, error) {
	addrs, err := lanneighbor.Addresses()
	if err != nil {
		return nil, err
	}
	var out []scanLink
	for _, a := range addrs {
		if p, ok := lanSubnet(a.IP, a.Bits); ok {
			out = append(out, scanLink{a.Name, a.LUID, a.IP, p})
		}
	}
	return out, nil
}

func (windowsLAN) Probe(_ context.Context, l scanLink, ip netip.Addr) string {
	return lanneighbor.MAC(l.LUID, ip)
}

func (windowsLAN) Name(ctx context.Context, ip netip.Addr) string {
	names, err := net.DefaultResolver.LookupAddr(ctx, ip.String())
	if err != nil || len(names) == 0 {
		return ""
	}
	return strings.TrimSuffix(names[0], ".")
}

// lanSubnet 定扫描网段：即便直连网段很大，也只扫本机地址所在 /24
// （与 GUI 局域网发现的收口口径一致）。
func lanSubnet(ip netip.Addr, bits int) (netip.Prefix, bool) {
	if !ip.Is4() || !ip.IsPrivate() || bits < 0 || bits > 31 {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(ip, max(24, bits)).Masked(), true
}

// targets 列出网段里要探测的地址（跳过本机与网络/广播地址）。
func (l scanLink) targets() []netip.Addr {
	base := l.Subnet.Masked().Addr()
	var ips []netip.Addr
	for ip := base; l.Subnet.Contains(ip); ip = ip.Next() {
		if ip == l.Local {
			continue
		}
		if l.Subnet.Bits() < 31 && (ip == base || !l.Subnet.Contains(ip.Next())) {
			continue
		}
		ips = append(ips, ip)
	}
	return ips
}

// probeOrder 把最可能有设备的地址排前：常见网关 .1 最先，然后离本机最近的，
// 其余按地址序（发现列表在前几秒就成形，而不是等最后一片地址，
// 排序口径与 GUI 局域网发现同源）。
func probeOrder(local netip.Addr, targets []netip.Addr) []netip.Addr {
	nearest := int(local.As4()[3])
	rank := func(ip netip.Addr) int {
		last := int(ip.As4()[3])
		switch {
		case last == 1:
			return -1
		case last > nearest:
			return last - nearest
		default:
			return nearest - last
		}
	}
	order := slices.Clone(targets)
	slices.SortFunc(order, func(a, b netip.Addr) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.Compare(b))
	})
	return order
}

// probeJob 是一次带链路归属的探测（MAC 查询必须按网卡 LUID 走，不能裸问地址）。
type probeJob struct {
	link scanLink
	ip   netip.Addr
}

// lanDevice 是一台被发现设备。
type lanDevice struct {
	IP   string `json:"ip"`
	MAC  string `json:"mac"`
	Name string `json:"name,omitempty"`
	Link string `json:"link,omitempty"`
}

// scanLAN 跑一轮有界探测：网段按 link 子串过滤、目标拼成一条全局队列、
// 总量截到 limit、有界并发探测；到 ctx 截止就收手。
// truncated 如实表达"大概率还有更多"，绝不把"没扫完"演成"扫完没有"。
func scanLAN(ctx context.Context, b lanBackend, linkFilter string, limit int) (resultPayload, error) {
	if limit <= 0 || limit > lanProbeLimit {
		limit = lanProbeLimit
	}
	links, err := b.Links()
	if err != nil {
		return nil, err
	}
	var matched []scanLink
	for _, l := range links {
		if linkFilter == "" || strings.Contains(strings.ToLower(l.Name), strings.ToLower(linkFilter)) {
			matched = append(matched, l)
		}
	}
	var queue []probeJob
	linkNames := make([]string, 0, len(matched))
	for _, l := range matched {
		if !slices.Contains(linkNames, l.Name) {
			linkNames = append(linkNames, l.Name)
		}
		for _, ip := range probeOrder(l.Local, l.targets()) {
			queue = append(queue, probeJob{l, ip})
		}
	}
	truncated := len(queue) > limit
	if truncated {
		queue = queue[:limit]
	}

	stopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		// 调用方没给截止就自己钉一个：无头工具不许无限期占着会话。
		stopCtx, cancel = context.WithTimeout(ctx, lanScanBudget)
		defer cancel()
	}

	var mu sync.Mutex
	var devices []lanDevice
	scanned := 0
	jobs := make(chan probeJob)
	var wg sync.WaitGroup
	for range min(lanProbeWorkers, max(len(queue), 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if stopCtx.Err() != nil {
					return
				}
				mac := b.Probe(stopCtx, j.link, j.ip)
				mu.Lock()
				scanned++
				if mac != "" {
					devices = append(devices, lanDevice{IP: j.ip.String(), MAC: mac, Link: j.link.Name})
				}
				mu.Unlock()
			}
		}()
	}
dispatch:
	for _, j := range queue {
		select {
		case jobs <- j:
		case <-stopCtx.Done():
			truncated = true
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if scanned < len(queue) {
		truncated = true
	}

	// 主机名只反查已发现设备、限量限时，查不到留空（不演"都有名"）。
	if n := min(len(devices), lanNameLimit); n > 0 {
		nameCtx, nameCancel := context.WithTimeout(context.WithoutCancel(ctx), lanNameBudget)
		defer nameCancel()
		var wgName sync.WaitGroup
		for i := range n {
			ip, err := netip.ParseAddr(devices[i].IP)
			if err != nil {
				continue
			}
			wgName.Add(1)
			go func(i int, ip netip.Addr) {
				defer wgName.Done()
				if name := b.Name(nameCtx, ip); name != "" {
					mu.Lock()
					devices[i].Name = name
					mu.Unlock()
				}
			}(i, ip)
		}
		wgName.Wait()
	}

	payload := resultPayload{
		"scanned":   scanned,
		"links":     linkNames,
		"devices":   devices,
		"count":     len(devices),
		"truncated": truncated,
	}
	if len(matched) == 0 {
		payload["note"] = "本机没有匹配的直连私有 IPv4 网段"
	}
	return payload, nil
}

// lanScanHandler 组 guixu_lan_scan 的处理器。
func lanScanHandler(b lanBackend) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		limit := req.GetInt("limit", lanProbeLimit)
		link := req.GetString("link", "")
		payload, err := scanLAN(ctx, b, link, limit)
		if err != nil {
			return mcp.NewToolResultErrorf("枚举本机网段失败：%v", err), nil
		}
		return textResult(payload)
	}
}

// lanScanTool 声明局域网发现工具：出网动作与有界面写进 description（包规 1）。
func lanScanTool() mcp.Tool {
	return mcp.NewTool(toolLanScan,
		mcp.WithDescription("对直连私有 IPv4 网段做一轮有界在线探测（ARP/邻接解析语义）："+
			"每网卡只扫本机所在 /24，单次调用总探测量上限 254 个地址，整轮限时。"+
			"不修改本机与任何设备状态，但属于主动出网动作，结果含网络拓扑（IP/MAC/反查主机名）。"+
			"可选参数 link 按网卡名子串过滤，limit 收小探测量（1-254）。"),
		mcp.WithString("link", mcp.Description("网卡名子串过滤；留空扫全部直连私有网段")),
		mcp.WithNumber("limit", mcp.Description("探测地址总上限，1-254，默认 254"),
			mcp.Min(1), mcp.Max(lanProbeLimit)),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(true),
	)
}
