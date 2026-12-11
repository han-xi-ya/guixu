package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	machineinfo "guixu/internal/platform/windows/sysinfo"
	gx "guixu/internal/ui"

	"guixu/internal/spec"
)

// systemMissingValue 缺失值的统一口径：界面与复制文本都不留空，写明「未采集到」，
// 把"没这项信息"和"这项信息本来就是空的"区分开。
const systemMissingValue = "未采集到"

// systemMaxLabel 键列的最大展示宽度（半角列）：再长的键也不把值挤成一列竖排。
const systemMaxLabel = 24

// systemField 卡片里的一行键值。sub=true 用次要文字呈现（驱动、SKU 这类补充信息）；
// mono=true 的值是标识符（MAC/IP/构建号），用等宽；missing=true 表示没采到。
type systemField struct {
	key     string
	value   string
	sub     bool
	mono    bool
	missing bool
	ratio   float64 // (0,1] 时在该行下方补一条用量条（内存水位、磁盘用量）
}

// systemGroup 一张卡片。full=true 的卡片不进栅格、整行铺开（磁盘、网络条目多、值长）；
// label 是键列宽（半角列），界面与复制文本共用同一口径，两边都对齐。
type systemGroup struct {
	title string
	note  string
	count int
	rows  []systemField
	label int
	full  bool
}

// systemPage 一次采集的呈现模型：顶部概览摘要 + 采集时间与警告（各占一行）+ 分组卡片。
type systemPage struct {
	headline  string   // 概览主行：计算机名
	facts     []string // 概览要点：系统、处理器、内存各一行
	tags      []string // 概览徽章：位数、特性更新、构建号、开机时长
	collected string   // 采集时间，单独成行
	warning   string   // 采集告警，单独成行
	groups    []systemGroup
}

// systemDisplayWidth 估算字符串的显示宽度：中日韩宽字符记 2 列，组合符记 0 列。
func systemDisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += systemRuneWidth(r)
	}
	return w
}

func systemRuneWidth(r rune) int {
	switch {
	case r < 0x20:
		return 0
	case unicode.Is(unicode.Han, r),
		unicode.Is(unicode.Hiragana, r),
		unicode.Is(unicode.Hangul, r),
		r >= 0x2E80 && r <= 0x303E, // CJK 符号与标点
		r >= 0x3041 && r <= 0x33FF, // 假名、兼容符号
		r >= 0x3400 && r <= 0x4DBF, // 扩展 A
		r >= 0x4E00 && r <= 0x9FFF, // 汉字
		r >= 0xAC00 && r <= 0xD7A3, // 韩文音节
		r >= 0xF900 && r <= 0xFAFF, // 兼容汉字
		r >= 0xFE30 && r <= 0xFE4F, // 兼容形式
		r >= 0xFF00 && r <= 0xFF60, // 全角形式
		r >= 0xFFE0 && r <= 0xFFE6:
		return 2
	case unicode.IsMark(r):
		return 0
	default:
		return 1
	}
}

// systemPad 把键补齐到 width 列（按显示宽度，不是字节数），供复制文本对齐。
func systemPad(s string, width int) string {
	if n := width - systemDisplayWidth(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// line 复制文本里的一行：键补齐到键列宽，值从统一列开始。
func (g systemGroup) line(f systemField) string {
	return systemPad(f.key, g.label) + "  " + f.value
}

// systemGroups 把只读采集到的档案整理成展示模型：分组固定、键值固定，缺项照实标注。
func systemGroups(r machineinfo.Report, at time.Time) systemPage {
	size := func(n uint64) string { return fmt.Sprintf("%.2f GiB", float64(n)/(1<<30)) }
	p := systemPage{collected: "采集于 " + at.Format("2006-01-02 15:04:05"), warning: strings.Join(r.Errors, "；")}
	group := func(title string) *systemGroup {
		p.groups = append(p.groups, systemGroup{title: title})
		return &p.groups[len(p.groups)-1]
	}
	add := func(g *systemGroup, key, value string) {
		g.rows = append(g.rows, systemFieldValue(key, value, false, false, 0))
	}
	sub := func(g *systemGroup, key, value string) {
		g.rows = append(g.rows, systemFieldValue(key, value, true, false, 0))
	}
	mono := func(g *systemGroup, key, value string) {
		g.rows = append(g.rows, systemFieldValue(key, value, false, true, 0))
	}
	subMono := func(g *systemGroup, key, value string) {
		g.rows = append(g.rows, systemFieldValue(key, value, true, true, 0))
	}
	// gauge 带用量条的行：secondary 决定它算补充信息（弱化文字）。
	gauge := func(g *systemGroup, key, value string, secondary bool, ratio float64) {
		g.rows = append(g.rows, systemFieldValue(key, value, secondary, false, ratio))
	}

	// 概览摘要：设备名打头，要点逐条，徽章收尾。
	p.headline = strings.TrimSpace(r.Machine.Hostname)
	if p.headline == "" {
		p.headline = systemMissingValue
	}
	osLine := strings.TrimSpace(r.OS.ProductName)
	if r.OS.Edition != "" {
		osLine = strings.TrimSpace(osLine + " " + r.OS.Edition)
	}
	if osLine != "" {
		p.facts = append(p.facts, "系统 "+osLine)
	}
	if cpu := strings.TrimSpace(r.CPU.Name); cpu != "" {
		threads := ""
		if r.CPU.Cores > 0 && r.CPU.Logical > 0 {
			threads = fmt.Sprintf("（%d 核 %d 线程）", r.CPU.Cores, r.CPU.Logical)
		}
		p.facts = append(p.facts, "处理器 "+cpu+threads)
	}
	if m := r.Memory; m.TotalBytes > 0 {
		p.facts = append(p.facts, fmt.Sprintf("内存 %s · 可用 %s · 占用 %d%%", size(m.TotalBytes), size(m.AvailableBytes), m.LoadPercent))
	}
	if r.OS.ProductName != "" {
		if r.OS.Is64Bit {
			p.tags = append(p.tags, "64 位")
		} else {
			p.tags = append(p.tags, "32 位")
		}
	}
	if r.OS.Version != "" {
		p.tags = append(p.tags, r.OS.Version)
	}
	if r.OS.Build != "" {
		p.tags = append(p.tags, "构建 "+r.OS.Build)
	}
	if r.OS.Uptime != "" {
		p.tags = append(p.tags, "已开机 "+r.OS.Uptime)
	}

	g := group("整机")
	h := r.Machine
	add(g, "计算机名", h.Hostname)
	add(g, "制造商", h.Manufacturer)
	add(g, "型号", h.Model)
	add(g, "BIOS", strings.TrimSpace(h.BIOSVendor+" "+h.BIOSVersion))
	if h.SystemSKU != "" {
		sub(g, "SKU", h.SystemSKU)
	}

	g = group("系统")
	o := r.OS
	g.note = "版本名按构建号规一（Win11 的注册表仍写 Windows 10）。"
	add(g, "产品", o.ProductName)
	add(g, "版本标识", o.Edition)
	add(g, "特性更新", o.Version)
	mono(g, "构建号", o.Build)
	if o.ProductName != "" {
		arch := "32 位"
		if o.Is64Bit {
			arch = "64 位"
		}
		add(g, "系统类型", arch)
	} else {
		add(g, "系统类型", "")
	}
	add(g, "装机日期", o.InstallDate)
	add(g, "已开机", o.Uptime)

	g = group("CPU")
	g.note = "主频取注册表标称值，非实时频率。"
	add(g, "型号", r.CPU.Name)
	add(g, "厂商", r.CPU.Vendor)
	add(g, "物理核心", systemCount(r.CPU.Cores))
	add(g, "逻辑处理器", systemCount(r.CPU.Logical))
	sub(g, "物理插槽", systemCount(r.CPU.Sockets))
	add(g, "主频", systemMHz(r.CPU.SpeedMHz))

	g = group("内存")
	g.note = "占用为采集瞬间的快照值。"
	m := r.Memory
	if m.TotalBytes > 0 {
		add(g, "总量", size(m.TotalBytes))
		add(g, "可用", size(m.AvailableBytes))
		gauge(g, "占用", fmt.Sprintf("%d%%（已用 %s）", m.LoadPercent, size(m.TotalBytes-m.AvailableBytes)), false, float64(m.LoadPercent)/100)
		if m.CommitLimit > 0 {
			sub(g, "提交", size(m.CommitTotal)+" / "+size(m.CommitLimit))
		}
	}

	g = group("显卡")
	g.note = "驱动信息取自显示设备注册表。"
	g.count = len(r.GPUs)
	for i, gpu := range r.GPUs {
		n := strconv.Itoa(i + 1)
		add(g, "显卡 "+n, gpu.Desc)
		sub(g, "驱动 "+n, strings.TrimSpace(gpu.Provider+" "+gpu.DriverVersion+" "+gpu.DriverDate))
	}

	g = group("显示器")
	g.note = "分辨率与刷新率为当前模式快照。"
	g.count = len(r.Displays)
	for i, d := range r.Displays {
		n := strconv.Itoa(i + 1)
		name := strings.TrimSpace(d.Name)
		if d.Primary {
			name = strings.TrimSpace(name + "（主）")
		}
		add(g, "显示器 "+n, name)
		mode := ""
		if d.Width > 0 && d.Height > 0 {
			mode = fmt.Sprintf("%d × %d", d.Width, d.Height)
		}
		if d.RefreshHz > 1 {
			mode = systemJoin(mode, fmt.Sprintf("%d Hz", d.RefreshHz))
		}
		if d.ColorBits > 0 {
			mode = systemJoin(mode, fmt.Sprintf("%d bit", d.ColorBits))
		}
		sub(g, "模式 "+n, mode)
	}

	g = group("磁盘")
	g.note = "容量与余量为采集瞬间的快照值；网络卷不查询容量。"
	g.count = len(r.Volumes)
	g.full = true
	for _, v := range r.Volumes {
		kind := map[string]string{"fixed": "固定磁盘", "removable": "可移动", "network": "网络卷", "cdrom": "光驱", "ramdisk": "内存盘", "unknown": "未知类型"}[v.Type]
		desc := kind
		if v.Label != "" {
			desc = systemJoin(desc, v.Label)
		}
		if v.FileSystem != "" {
			desc = systemJoin(desc, v.FileSystem)
		}
		add(g, v.Letter, desc)
		switch {
		case v.Type == "network":
			sub(g, "容量", "网络卷不查询容量")
		case v.TotalBytes > 0:
			gauge(g, "容量", systemVolumeUsage(size, v), true, float64(v.TotalBytes-v.FreeBytes)/float64(v.TotalBytes))
		default:
			sub(g, "容量", "")
		}
	}

	g = group("网络")
	g.note = "本机接口清单；网关与 DNS 见「IP 查看与网络诊断」。"
	g.count = len(r.Network)
	g.full = true
	for _, n := range r.Network {
		state := "已停用"
		if n.Up {
			state = "已启用"
		}
		if n.Loopback {
			state = systemJoin(state, "环回")
		}
		if n.MTU > 0 {
			state = systemJoin(state, fmt.Sprintf("MTU %d", n.MTU))
		}
		add(g, n.Name, state)
		subMono(g, "MAC", n.MAC)
		subMono(g, "地址", strings.Join(n.Addresses, "、"))
	}

	for i := range p.groups {
		if len(p.groups[i].rows) == 0 {
			continue
		}
		label := 0
		for _, f := range p.groups[i].rows {
			if w := systemDisplayWidth(f.key); w > label {
				label = w
			}
		}
		if label > systemMaxLabel {
			label = systemMaxLabel
		}
		p.groups[i].label = label
	}
	return p
}

// systemFieldValue 归一一行键值：空值一律落到「未采集到」，界面与复制文本同一口径。
func systemFieldValue(key, value string, sub, mono bool, ratio float64) systemField {
	f := systemField{key: strings.TrimSpace(key), value: strings.TrimSpace(value), sub: sub, mono: mono, ratio: ratio}
	if f.value == "" {
		f.value = systemMissingValue
		f.missing = true
		f.ratio = 0
	}
	return f
}

// systemCount 数值型档案项：0 视为没采到，不显示"0 核"这种误导值。
func systemCount(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprint(n)
}

func systemMHz(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("%d MHz", n)
}

// systemJoin 用「 · 」串起概要片段，跳过空段，省掉满屏的 TrimSpace。
func systemJoin(prefix, part string) string {
	part = strings.TrimSpace(part)
	if part == "" {
		return prefix
	}
	if strings.TrimSpace(prefix) == "" {
		return part
	}
	return prefix + " · " + part
}

func systemVolumeUsage(size func(uint64) string, v machineinfo.VolumeInfo) string {
	used := v.TotalBytes - v.FreeBytes
	return fmt.Sprintf("已用 %s / %s（余 %s）", size(used), size(v.TotalBytes), size(v.FreeBytes))
}

// text 复制用的纯文本报告：概览在前，采集时间与警告各占一行，分组键值对齐。
func (p systemPage) text() string {
	var b strings.Builder
	if p.headline != "" {
		fmt.Fprintln(&b, p.headline)
	}
	for _, f := range p.facts {
		fmt.Fprintln(&b, f)
	}
	if len(p.tags) > 0 {
		fmt.Fprintln(&b, strings.Join(p.tags, " · "))
	}
	fmt.Fprintln(&b)
	fmt.Fprintln(&b, p.collected)
	if p.warning != "" {
		fmt.Fprintln(&b, "部分信息采集受限："+p.warning)
	}
	for _, g := range p.groups {
		fmt.Fprintln(&b, "\n【"+g.title+"】")
		if len(g.rows) == 0 {
			fmt.Fprintln(&b, systemMissingValue)
			continue
		}
		for _, f := range g.rows {
			fmt.Fprintln(&b, g.line(f))
		}
	}
	return b.String()
}

func newSystemReportView(inv *app.Invalidator) func(ui.C) {
	return systemReportView(machineinfo.Snapshot, func(fn func()) { inv.Post(fn) }, ui.SetClipboardText)
}

func systemReportView(load func() machineinfo.Report, post func(func()), copyText func(string) error) func(ui.C) {
	var page systemPage
	var busy, started bool
	var notice string
	refresh := func() {
		busy = true
		started = true
		notice = ""
		go func() { snapshot := systemGroups(load(), time.Now()); post(func() { page = snapshot; busy = false }) }()
	}
	return func(c ui.C) {
		if !started {
			refresh()
		}
		shell := gx.PageShell{
			ID:      spec.FeatureSysInfo,
			Kind:    "系统工具",
			Title:   "系统信息",
			Summary: "本机软硬件档案。只读采集，不修改系统或进程。",
			Scroll:  func(string) string { return "滚动系统档案" },
		}
		shell.View(c, func(string) {
			ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				label := "重新采集"
				if busy {
					label = "采集中…"
				}
				if ui.Button(c.Key("refresh"), label).Disabled(busy).Clicked() {
					refresh()
				}
				if ui.Button(c.Key("copy"), "复制报告").Outline().Disabled(busy || len(page.groups) == 0).Clicked() {
					if err := copyText(page.text()); err != nil {
						notice = "复制失败：" + err.Error()
					} else {
						notice = "报告已复制"
					}
				}
				if notice != "" {
					systemChip(c, strings.HasPrefix(notice, "复制失败"), notice)
				}
			})
			if page.headline == "" {
				ui.Wrap(c, "正在采集本机档案…").Muted()
				return
			}
			systemOverviewCard(c, page)
			ui.Grid(c.Key("cards"), 320).FillWidth().Gap(10).Children(func() {
				for _, g := range page.groups {
					if !g.full {
						systemCard(c, g)
					}
				}
			})
			for _, g := range page.groups {
				if g.full {
					systemCard(c, g)
				}
			}
		})
	}
}

// systemChip 小徽章：概览里的位数/构建号，以及操作反馈。
func systemChip(c ui.C, warn bool, text string) {
	fg := c.Theme().Primary
	if warn {
		fg = c.Theme().WarningColor()
	}
	ui.Text(c, text).FontSize(11).Weight(ui.WeightMedium).Color(fg).Shrink(0).
		Background(fg.WithAlpha(0.12).Over(c.Theme().Card)).PadX(8).PadY(2).Radius(6)
}

// systemOverviewCard 顶部摘要：设备名 + 徽章，要点逐行，采集时间与警告各占一行。
func systemOverviewCard(c ui.C, p systemPage) {
	gx.SectionCard(c, "本机概览", func() {
		// 设备名与徽章同排：窄屏时徽章换行，不被裁掉一半。
		ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			name := ui.Text(c, p.headline).FontSize(c.Theme().Metrics.ScaledText(22)).Bold()
			if p.headline == systemMissingValue {
				name.Muted()
			}
			for i, tag := range p.tags {
				systemChip(c.Key("tag-"+strconv.Itoa(i)), false, tag)
			}
		})
		for i, f := range p.facts {
			ui.Wrap(c.Key("fact-"+strconv.Itoa(i)), f).FillWidth().FontSize(c.Theme().Metrics.ScaledText(13))
		}
		ui.Divider(c).FillWidth()
		ui.Wrap(c, p.collected).FillWidth().Muted()
		if p.warning != "" {
			ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				systemChip(c.Key("warn-tag"), true, "采集受限")
				ui.Wrap(c, "部分信息采集受限："+p.warning).Color(c.Theme().WarningColor())
			})
		}
	})
}

// systemCard 一组键值：标题（带条目数）+ 弱化说明 + 键列等宽、值列对齐的行。
func systemCard(c ui.C, g systemGroup) {
	title := g.title
	if g.count > 0 {
		title = fmt.Sprintf("%s · %d 项", g.title, g.count)
	}
	gx.SectionCard(c, title, func() {
		if g.note != "" {
			ui.Wrap(c, g.note).FillWidth().FontSize(11).Muted()
		}
		if len(g.rows) == 0 {
			ui.Wrap(c, systemMissingValue).FillWidth().Muted()
			return
		}
		unit := c.Theme().Metrics.FontSizeM
		if unit < 10 {
			unit = 13 // 半角列宽兜底：主题度量缺失时键列也不塌成 0 宽
		}
		labelPx := float32(g.label) * unit * 0.56
		for i, f := range g.rows {
			k := c.Key("row-" + strconv.Itoa(i))
			ui.Row(k).FillWidth().Gap(10).Items(ui.Start).Children(func() {
				ui.Text(k, f.key).Width(labelPx).FontSize(11).Muted()
				ui.Column(k.Key("value")).Grow(1).Gap(3).Children(func() {
					v := ui.Wrap(k, f.value).FillWidth()
					if f.mono && !f.missing {
						v.Mono()
					}
					if f.sub || f.missing {
						v.Muted()
					}
					if f.ratio > 0 {
						ui.Progress(k.Key("ratio"), float32(f.ratio)).Label(g.title + " " + f.key).FillWidth().MaxWidth(420)
					}
				})
			})
		}
	})
}
