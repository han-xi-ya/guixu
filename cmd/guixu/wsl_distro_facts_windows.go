package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"golang.org/x/sys/windows/registry"
	"guixu/internal/platform/windows/fileinfo"
	gx "guixu/internal/ui"
)

// FILE_ATTRIBUTE_SPARSE_FILE marks a thin-provisioned VHDX: only for such a
// file does FILE_STANDARD_INFO's allocation size (real clusters, the same
// measure 旧实现takes via GetCompressedFileSizeW) fall below the logical length.
const attrSparseFile = 0x200

type distroFact struct {
	name, base, generation string
	pfn                    string
	vhdName                string
	vhdErr                 error
	isDefault, running     bool
}

func readDistroFacts(ctx context.Context) ([]distroFact, error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, lifecycleLxss, registry.READ)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	def, _, err := root.GetStringValue("DefaultDistribution")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return nil, err
	}
	keys, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	var facts []distroFact
	for _, id := range keys {
		k, err := registry.OpenKey(root, id, registry.QUERY_VALUE)
		if err != nil {
			return nil, err
		}
		name, _, ne := k.GetStringValue("DistributionName")
		base, _, be := k.GetStringValue("BasePath")
		version, _, ve := k.GetIntegerValue("Version")
		vhd, _, vhdErr := k.GetStringValue("VhdFileName")
		if errors.Is(vhdErr, registry.ErrNotExist) {
			vhd, vhdErr = "ext4.vhdx", nil
		}
		// Store-borne distros carry a PackageFamilyName; plain imports do not.
		pfn, _, pe := k.GetStringValue("PackageFamilyName")
		if errors.Is(pe, registry.ErrNotExist) {
			pfn = ""
		}
		k.Close()
		if errors.Is(ne, registry.ErrNotExist) {
			continue
		}
		if err := errors.Join(ne, be); err != nil {
			return nil, err
		}
		if pe != nil && !errors.Is(pe, registry.ErrNotExist) {
			return nil, pe
		}
		gen := "未知"
		if ve == nil {
			gen = fmt.Sprintf("WSL %d", version)
		}
		facts = append(facts, distroFact{name: name, base: base, generation: gen, pfn: pfn, vhdName: vhd, vhdErr: vhdErr, isDefault: strings.EqualFold(id, def)})
	}
	if len(facts) == 0 {
		return nil, nil
	}
	running, err := wslPortDistros(ctx)
	if err != nil {
		return nil, err
	}
	for i := range facts {
		facts[i].running = slices.Contains(running, facts[i].name)
	}
	slices.SortFunc(facts, func(a, b distroFact) int { return strings.Compare(a.name, b.name) })
	return facts, nil
}

// Recheck the live list on click, not the potentially stale view snapshot.
// WSL's list and exec are separate operations; concurrent termination can race them.
// The IPv4 channels mirror 旧实现's forensics: hostname -I first, then the
// structured `ip -4 -o` listing when the shortcut yields nothing.
func distroNetwork(ctx context.Context, name string, list func(context.Context) ([]string, error), run func(context.Context, string, ...string) (string, error)) (string, error) {
	names, err := list(ctx)
	if err != nil {
		return "", err
	}
	if !slices.Contains(names, name) {
		return "", errors.New("实例已停止，未查询网络")
	}
	const probe = `printf 'ip\t%s\nmode\t%s\n' "$(hostname -I 2>/dev/null)" "$(wslinfo --networking-mode 2>/dev/null)"`
	out, err := run(ctx, "wsl.exe", "--distribution", name, "--exec", "/bin/sh", "-c", probe)
	if err != nil {
		return "", err
	}
	ip, mode := "", "不可用"
	for _, line := range strings.Split(out, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok {
			continue
		}
		switch key {
		case "ip":
			ip = guestIPv4(val)
		case "mode":
			if strings.TrimSpace(val) != "" {
				mode = strings.TrimSpace(val)
			}
		}
	}
	if ip == "" {
		if out, err := run(ctx, "wsl.exe", "--distribution", name, "--exec", "ip", "-4", "-o", "addr", "show", "scope", "global"); err == nil {
			ip = guestIPv4(out)
		}
	}
	host := hostNetworkMode()
	var b strings.Builder
	fmt.Fprintf(&b, "IP：%s\n网络模式：%s", orUnavailable(ip), mode)
	fmt.Fprintf(&b, "\n宿主 .wslconfig 模式：%s", host)
	if host == "mirrored" {
		b.WriteString("\n本机为镜像网络：发行版与 Windows 共用网络接口，IP 即宿主机 IP，本机 localhost 直通其服务")
	}
	if ip == "" {
		b.WriteString("\n未取到发行版 IPv4（NAT 模式下重启后会变化）")
	}
	return b.String(), nil
}

func orUnavailable(s string) string {
	if s == "" {
		return "不可用"
	}
	return s
}

// guestIPv4 takes the first valid IPv4 out of mixed whitespace/NUL output,
// tolerating a CIDR suffix (旧实现's firstIPv4 semantics: the address column
// precedes brd, so the first hit is the interface's primary address).
func guestIPv4(out string) string {
	for _, tok := range strings.FieldsFunc(out, func(r rune) bool { return r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '\x00' }) {
		if i := strings.IndexByte(tok, '/'); i >= 0 {
			tok = tok[:i]
		}
		if ip := net.ParseIP(strings.TrimSpace(tok)); ip != nil && ip.To4() != nil {
			return ip.String()
		}
	}
	return ""
}

// hostNetworkMode reads the effective host-side networking mode from the
// user's .wslconfig without entering any guest: [networking] networkingMode,
// falling back to the legacy [wsl2] spelling. Absent file or key means the
// platform default (nat); a written but unknown value reports "unknown"
// rather than being folded into nat (旧实现's hostNetworkMode口径).
func hostNetworkMode() string {
	p, err := wcfgPath()
	if err != nil {
		return "nat"
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "nat"
	}
	v, found := wslconfigNetworkingMode(string(data))
	if !found {
		return "nat"
	}
	if !slices.Contains([]string{"nat", "bridged", "mirrored", "none", "virtioproxy"}, v) {
		return "unknown"
	}
	return v
}

// wslconfigNetworkingMode extracts networkingMode from the [networking]
// section, or from [wsl2] when only the legacy spelling exists. Strips row
// comments and normalizes case, like 旧实现's extractNetworkingMode.
func wslconfigNetworkingMode(text string) (string, bool) {
	mode, found := "", false
	section := ""
	for line := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "\ufeff"))
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			section = strings.ToLower(strings.TrimSpace(t[1 : len(t)-1]))
			continue
		}
		if section != "networking" && section != "wsl2" {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "networkingMode") {
			continue
		}
		v = strings.TrimSpace(v)
		if j := strings.IndexAny(v, "#;"); j >= 0 && (j == 0 || v[j-1] == ' ') {
			v = strings.TrimSpace(v[:j])
		}
		v = strings.ToLower(v)
		if section == "networking" {
			return v, true
		}
		if !found || mode == "" {
			mode, found = v, true
		}
	}
	return mode, found
}

// FILE_STANDARD_INFO gives EOF and allocated bytes from the same open file.
func distroHostDisk(f distroFact) (string, error) {
	if f.generation != "WSL 2" {
		return "", fmt.Errorf("%s：不提供 WSL 2 VHDX 数据", f.generation)
	}
	if f.vhdErr != nil {
		return "", fmt.Errorf("读取 VhdFileName：%w", f.vhdErr)
	}
	if !filepath.IsAbs(f.base) || !filepath.IsLocal(f.vhdName) || filepath.Base(f.vhdName) != f.vhdName || f.vhdName == "." {
		return "", errors.New("无效的 VHDX 登记路径")
	}
	path := filepath.Join(f.base, f.vhdName)
	st, err := fileinfo.StandardInfo(path)
	if err != nil {
		return "", err
	}
	sparse := "未知（读取文件属性失败）"
	if attrs, aerr := fileinfo.Attributes(path); aerr == nil {
		if attrs&fileinfo.Attrs(attrSparseFile) != 0 {
			sparse = "是（宿主占用为真实簇数，逻辑长度大于实占）"
		} else {
			sparse = "否"
		}
	}
	return fmt.Sprintf("%s\nVHDX 文件逻辑长度：%d 字节\n宿主文件占用：%d 字节\n稀疏标志：%s", path, st.EndOfFile, st.AllocationSize, sparse), nil
}

func distroGuestDisk(ctx context.Context, name string, list func(context.Context) ([]string, error), run func(context.Context, string, ...string) (string, error)) (string, error) {
	names, err := list(ctx)
	if err != nil {
		return "", err
	}
	if !slices.Contains(names, name) {
		return "", errors.New("实例已停止，未查询来宾用量")
	}
	out, err := run(ctx, "wsl.exe", "--distribution", name, "--exec", "df", "-Pk", "/")
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(lines) != 2 || len(fields) < 6 || fields[len(fields)-1] != "/" {
		return "", errors.New("无法解析 df -Pk / 的根文件系统数据")
	}
	n := len(fields)
	for _, s := range fields[n-5 : n-2] {
		if _, err := strconv.ParseUint(s, 10, 64); err != nil {
			return "", fmt.Errorf("无效的 df 块数：%w", err)
		}
	}
	return fmt.Sprintf("来宾根文件系统 /（KiB）\n总量：%s · 已用：%s · 可用：%s", fields[n-5], fields[n-4], fields[n-3]), nil
}

// wslFactsPanel is the shared 实例详情 state: the distro console reads the same
// snapshot for its status badges, and the details card drives the per-distro
// disk/network reads. A failed read never paints a state as fact.
type wslFactsPanel struct {
	inv       *app.Invalidator
	list      ipJob[[]distroFact]
	network   ipJob[string]
	host      ipJob[string]
	guest     ipJob[string]
	hostName  string
	guestName string
	selected  string
	urgent    bool
	started   bool
}

func newWslFactsPanel(inv *app.Invalidator) *wslFactsPanel {
	return &wslFactsPanel{inv: inv}
}

// frame starts the first read, applies a pending action recheck and polls every
// job so the console rows and the details card read one snapshot.
func (p *wslFactsPanel) frame() {
	if p.urgent {
		p.urgent = false
		p.selected = ""
		p.hostName, p.guestName = "", ""
		p.network = ipJob[string]{}
		p.list.restart(p.inv.Invalidate, 20*time.Second, readDistroFacts)
	}
	if !p.started {
		p.started = true
		p.list.start(p.inv.Invalidate, 20*time.Second, readDistroFacts)
	}
	p.list.poll()
	p.network.poll()
	p.host.poll()
	p.guest.poll()
}

// recheck runs on the next frame after an instance action settles.
func (p *wslFactsPanel) recheck() { p.urgent = true }

// fact returns the snapshot entry for one registered distro, or false while the
// snapshot is loading or failed.
func (p *wslFactsPanel) fact(name string) (distroFact, bool) {
	if p.list.done != nil || strings.HasPrefix(p.list.status, "失败") {
		return distroFact{}, false
	}
	for _, f := range p.list.value {
		if f.name == name {
			return f, true
		}
	}
	return distroFact{}, false
}

// details renders the inline 实例详情 block inside the selected distro's row
// editor: package identity plus the host/guest disk and network probes.
func (p *wslFactsPanel) details(c ui.C, fact distroFact) {
	network, host, guest := &p.network, &p.host, &p.guest
	busy := p.list.done != nil || network.done != nil || host.done != nil || guest.done != nil
	if fact.pfn != "" {
		ui.Wrap(c, "商店包身份："+fact.pfn).FontSize(12).Muted().Ellipsis()
	} else {
		ui.Wrap(c, "商店包身份：无（非商店安装形态）").FontSize(12).Muted()
	}
	ui.Flow(c.Key("ops")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
		if gx.Button(c.Key("host"), "查看宿主磁盘占用", gx.ButtonInline).Outline().Disabled(busy).Clicked() {
			p.hostName = fact.name
			host.start(p.inv.Invalidate, 15*time.Second, func(context.Context) (string, error) { return distroHostDisk(fact) })
		}
		if gx.Button(c.Key("guest"), "查询来宾根文件系统用量", gx.ButtonInline).Outline().Disabled(busy || !fact.running).Clicked() {
			p.guestName = fact.name
			name := fact.name
			guest.start(p.inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) {
				return distroGuestDisk(ctx, name, wslPortDistros, lifecycleRun)
			})
		}
		if gx.Button(c.Key("net"), "查询 "+fact.name+" 的 IP / 网络模式", gx.ButtonInline).Outline().Disabled(busy || !fact.running).Clicked() {
			p.selected = fact.name
			name := fact.name
			network.start(p.inv.Invalidate, 15*time.Second, func(ctx context.Context) (string, error) {
				return distroNetwork(ctx, name, wslPortDistros, lifecycleRun)
			})
		}
	})
	if p.hostName == fact.name && (host.status != "" || host.value != "") {
		wslResultBox(c.Key("host-res"), host.status, host.value)
	}
	if p.guestName == fact.name && (guest.status != "" || guest.value != "") {
		wslResultBox(c.Key("guest-res"), guest.status, guest.value)
	}
	if p.selected == fact.name && (network.status != "" || network.value != "") {
		wslResultBox(c.Key("net-res"), network.status, network.value)
	}
}

// failure returns the list read's error status, if any, for inline display.
func (p *wslFactsPanel) failure() string {
	if p.list.done == nil && strings.HasPrefix(p.list.status, "失败") {
		return p.list.status
	}
	return ""
}
