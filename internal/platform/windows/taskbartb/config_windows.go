//go:build windows

package taskbartb

// ———— TaskbarTB.ini 的解析与序列化（方案 B：配置写回已生效）————
//
// 格式口径全部以机主实测样本为准（机主旧释放位 build/guixudata/taskbartb/TaskbarTB.ini，
// 现为 versions/taskbartb/<版本>/ 下同名单一文件，
// 由 TaskbarTB 1.52 自己写出）：UTF-16 LE + BOM、CRLF 换行、`[Settings]` 段内
// `Key=Value` 全为紧凑写法（等号两侧无空格），`#` 开头是整行注释。
// ini_template.txt 就是那份样本（只把 WhiteTextOriginal 拨回"未改动"的 -1、
// HideTrayIcon 拨成 1——归墟默认藏自身托盘图标），
// 新建配置文件以它为底，保证生成的文件与软件自产的同形。
//
// 读写纪律：
//   - 未知键、注释、空行一律原样透传（本包只认 iniSpecs 列出的键）；
//   - 写回幂等：同一份配置重复写，第二次起字节不变、不动 mtime；
//   - 坏行（无等号、值不是数字、缺段）不炸：该行原样保留，字段回落默认值。
//
// 透明度口径注意：TaskbarTB 的 Opacity 是 **0-100**（0 = 完全透明），不是
// 0-255；页面与校验都按 0-100 来，与盘上文件逐字一致。

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// IniFileName 是 TaskbarTB 在释放目录里的配置文件名。
const IniFileName = "TaskbarTB.ini"

//go:embed ini_template.txt
var iniTemplate []byte

// Config 是 TaskbarTB `[Settings]` 的归墟侧镜像。
//
// "程序内部使用"的键（WhiteTextOriginal、Win10ModeOriginal、OpacityMemory 与
// [Version].Ver）刻意**不进结构**——INI 自己声明"请不要手动修改"，归墟原样
// 透传、绝不代改。
type Config struct {
	Mode                   int    // 平时外观：0=全透明 1=模糊 2=亚克力 3=纯色 4=系统默认
	Color                  string // 任务栏底色，#RRGGBB
	Opacity                int    // 平时不透明度 0-100（0 = 完全透明）
	MaximizedMode          int    // 有窗口最大化时的外观：-1=不改变，其余同 Mode
	MaximizedOpacity       int    // 有窗口最大化时的不透明度 0-100
	MaximizedOverlap       bool   // 窗口挡住任务栏时是否也用"最大化时"外观
	AutoReapply            bool   // 资源管理器重启后自动重新应用
	PauseOnFullscreen      bool   // 全屏程序在前台时暂停
	RestoreOnExit          bool   // 退出时恢复系统默认外观
	Win11ModuleDisabled    bool   // Win11 模块是否已被自动停用
	AutoWhiteText          bool   // 透明时自动把任务栏文字设为白色
	TrayMode               int    // 仅 Win11：托盘面板外观，-1=不使用，其余同 Mode
	TrayOpacity            int    // 仅 Win11：托盘面板不透明度 0-100
	TrayColor              string // 仅 Win11：托盘面板底色 #RRGGBB
	TaskbarOverflowFollow  bool   // 仅 Win11：溢出面板跟随任务栏"平时"外观
	QuickSettingsFollow    bool   // 仅 Win11：快速设置面板跟随托盘面板外观
	QuickSettingsWhiteText bool   // 仅 Win11：快速设置面板透明/偏深时用白色文字
	PanelOverWindow        int    // 仅 Win11：面板后面有窗口时的外观 0-3
	Log                    bool   // 是否写 TaskbarTB.log
	HideTrayIcon           bool   // 是否隐藏 TaskbarTB 自身托盘图标
	StartMenuNormal        bool   // 仅 Win10：打开开始菜单等时任务栏暂复系统外观
}

// DefaultConfig 是"归墟出厂"的一档：与实测样本（1.52 新建时自写的默认值）逐项一致，
// 唯二有意偏离：WhiteTextOriginal=-1（不带实测机的内部状态）、HideTrayIcon=true
// （归墟托管场景默认藏掉 TaskbarTB 自身托盘图标，机主可在设置面板开关拨回）。
func DefaultConfig() Config {
	return Config{
		Mode:                   0,
		Color:                  "#000000",
		Opacity:                0,
		MaximizedMode:          -1,
		MaximizedOpacity:       0,
		MaximizedOverlap:       true,
		AutoReapply:            true,
		PauseOnFullscreen:      false,
		RestoreOnExit:          true,
		Win11ModuleDisabled:    false,
		AutoWhiteText:          true,
		TrayMode:               -1,
		TrayOpacity:            0,
		TrayColor:              "#000000",
		TaskbarOverflowFollow:  true,
		QuickSettingsFollow:    false,
		QuickSettingsWhiteText: false,
		PanelOverWindow:        1,
		Log:                    true,
		HideTrayIcon:           true,
		StartMenuNormal:        false,
	}
}

// ModeOption 是"平时外观"下拉的一档：数值与文案都由平台层单点给出（判据②）。
type ModeOption struct {
	Value int
	Label string
}

// ModeOptions 返回 Mode 的全部合法档位（口径 = 实测 INI 的注释表）。
func ModeOptions() []ModeOption {
	return []ModeOption{
		{0, "全透明"},
		{1, "模糊"},
		{2, "亚克力"},
		{3, "纯色"},
		{4, "系统默认"},
	}
}

// TrayModeOptions 返回托盘面板外观（TrayMode）的全部合法档位。
// 口径 = 实测 INI 注释（仅 Win11）：-1=不使用，4=跟随任务栏——
// 与任务栏本体的 Mode 表不同档，别混用。
func TrayModeOptions() []ModeOption {
	return []ModeOption{
		{-1, "不自定义"},
		{0, "全透明"},
		{1, "模糊"},
		{2, "亚克力"},
		{3, "纯色"},
		{4, "跟随任务栏"},
	}
}

// MaximizedModeOptions 返回"窗口最大化时"外观（MaximizedMode）的合法档位：
// 比平时多一档 -1=不改变（沿用平时外观），其余同 ModeOptions。
func MaximizedModeOptions() []ModeOption {
	return []ModeOption{
		{-1, "不改变"},
		{0, "全透明"},
		{1, "模糊"},
		{2, "亚克力"},
		{3, "纯色"},
		{4, "系统默认"},
	}
}

// PanelOverWindowOptions 返回"面板后有窗口时外观"（PanelOverWindow）的合法档位
// （仅 Win11；口径 = 实测 INI 注释表）。
func PanelOverWindowOptions() []ModeOption {
	return []ModeOption{
		{0, "不改变"},
		{1, "系统磨砂"},
		{2, "模糊加深"},
		{3, "纯色"},
	}
}

// OpacityText 把不透明度算成给人看的文案（如 "60%"），换算只在这里做一次。
func OpacityText(v int) string { return strconv.Itoa(v) + "%" }

// normalizeColor 把底色规整为大写 `#RRGGBB`（容忍手滑小写与漏 #）；
// 形状救不回来的原样留着，由 Validate 如实拦下。
func normalizeColor(s string) string {
	if v := parseColorKeep(s, ""); v != "" {
		return v
	}
	return s
}

// normalize 在写盘前统一字段形状，保证"写入 → 读回"必相等。
func (c Config) normalize() Config {
	c.Color = normalizeColor(c.Color)
	c.TrayColor = normalizeColor(c.TrayColor)
	return c
}

// Validate 如实检查一份配置能不能写回；错误文案直接可上屏。
// Normalize 导出给页面：自动应用前把草稿规整成落盘形状（底色大写补 #），
// 保证屏面显示的永远是"将要写进去的那份"。
func Normalize(c Config) Config { return c.normalize() }

// Validate 如实检查一份配置能不能写回；错误文案直接可上屏。
func Validate(c Config) error {
	switch {
	case !inSet(c.Mode, 0, 1, 2, 3, 4):
		return fmt.Errorf("外观模式只能是 %s 之一", modeRangeText())
	case !inSet(c.MaximizedMode, -1, 0, 1, 2, 3, 4):
		return errors.New("最大化时的外观只能是 -1（不改变）或 0-4")
	case c.Opacity < 0 || c.Opacity > 100:
		return errors.New("不透明度需在 0 到 100 之间（0 = 完全透明）")
	case c.MaximizedOpacity < 0 || c.MaximizedOpacity > 100:
		return errors.New("最大化时的不透明度需在 0 到 100 之间")
	case !validColor(c.Color):
		return fmt.Errorf("底色格式应为 #RRGGBB，当前是 %q", c.Color)
	case !inSet(c.TrayMode, -1, 0, 1, 2, 3, 4):
		return errors.New("托盘面板外观只能是 -1（不使用）或 0-4")
	case c.TrayOpacity < 0 || c.TrayOpacity > 100:
		return errors.New("托盘面板不透明度需在 0 到 100 之间")
	case !validColor(c.TrayColor):
		return fmt.Errorf("托盘面板底色格式应为 #RRGGBB，当前是 %q", c.TrayColor)
	case !inSet(c.PanelOverWindow, 0, 1, 2, 3):
		return errors.New("面板后有窗口的外观只能是 0-3")
	}
	return nil
}

func modeRangeText() string {
	var names []string
	for _, o := range ModeOptions() {
		names = append(names, fmt.Sprintf("%d=%s", o.Value, o.Label))
	}
	return strings.Join(names, "、")
}

func inSet(v int, set ...int) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

func validColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		switch {
		case r >= '0' && r <= '9', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}

// ———— INI 文档模型（保序、保注释、保未知键）————

// iniDoc 是"原文行序列 + [Settings] 键索引"：序列化时原行原样写回，
// 只有 setConfig 明确改过的键行会被重写。
type iniDoc struct {
	lines       []string
	enc         int               // 检出编码，原样写回
	nl          string            // 检出换行，原样写回
	keyLines    map[string][]int  // 小写键名 → [Settings] 内的行号（出现序）
	keyText     map[string]string // 小写键名 → 文件里的原始拼写（首现）
	keyValue    map[string]string // 小写键名 → 末次出现的原值文本（后现者生效）
	settingsAt  int               // [Settings] 头行号；-1 = 没有这段
	settingsEnd int               // [Settings] 段尾（下一段头行号或 len(lines)）
}

const (
	encUTF8 = iota
	encUTF8BOM
	encUTF16LE
	encUTF16BE
)

// parseINI 按实测样本口径解码 TaskbarTB.ini。只有"字节压根解不出文本"
// （UTF-16 长度不对齐）才算错误；语法坏行一律原样透传。
func parseINI(data []byte) (*iniDoc, error) {
	text, enc, err := decodeINI(data)
	if err != nil {
		return nil, err
	}
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1] // 末尾换行是行结束符，不算空行
	}
	d := &iniDoc{
		lines:       lines,
		enc:         enc,
		nl:          nl,
		keyLines:    map[string][]int{},
		keyText:     map[string]string{},
		keyValue:    map[string]string{},
		settingsAt:  -1,
		settingsEnd: len(lines),
	}
	inSettings := false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]"):
			// 段头：`[Settings]` 段内才认键；首个段头之后遇到的下一个段头就是段尾。
			inSettings = strings.EqualFold(strings.TrimSpace(t[1:len(t)-1]), "settings")
			if d.settingsAt < 0 && inSettings {
				d.settingsAt = i
			} else if d.settingsAt >= 0 && i > d.settingsAt && d.settingsEnd == len(lines) {
				d.settingsEnd = i
			}
			continue
		}
		if !inSettings || strings.HasPrefix(t, "#") || strings.HasPrefix(t, ";") {
			continue
		}
		j := strings.IndexByte(t, '=')
		if j <= 0 { // 无等号或没键名的坏行：原样留着，不炸
			continue
		}
		key := strings.ToLower(strings.TrimSpace(t[:j]))
		d.keyLines[key] = append(d.keyLines[key], i)
		if _, ok := d.keyText[key]; !ok {
			d.keyText[key] = strings.TrimSpace(t[:j])
		}
		d.keyValue[key] = strings.TrimSpace(t[j+1:])
	}
	return d, nil
}

// config 从文档提取配置：未知键忽略，值解析不动的字段保持默认。
func (d *iniDoc) config() Config {
	c := DefaultConfig()
	for _, sp := range iniSpecs {
		raw, ok := d.keyValue[strings.ToLower(sp.name)]
		if !ok {
			continue
		}
		sp.read(&c, raw)
	}
	return c
}

// setConfig 把配置逐键写回文档：已有的键行原位重写（保留原键名拼写），
// 缺失的键按样本顺序补进 [Settings] 段尾；文档索引同步更新，同一文档
// 连调两次 setConfig 也只会重写、不会重复补键。
func (d *iniDoc) setConfig(c Config) {
	var appended []string
	var appendedKeys []string // 与 appended 同序的小写键名
	for _, sp := range iniSpecs {
		key := strings.ToLower(sp.name)
		want := sp.write(c)
		if hits := d.keyLines[key]; len(hits) > 0 {
			for _, i := range hits {
				d.lines[i] = d.keyText[key] + "=" + want
			}
			d.keyValue[key] = want
			continue
		}
		appended = append(appended, sp.name+"="+want)
		appendedKeys = append(appendedKeys, key)
		d.keyText[key] = sp.name
		d.keyValue[key] = want
	}
	if len(appended) == 0 {
		return
	}
	at := d.settingsEnd
	if d.settingsAt < 0 {
		keyStart := len(d.lines) + 2 // 空行、[Settings] 段头之后才是键行
		d.lines = append(d.lines, "", "[Settings]")
		d.settingsAt = keyStart - 1
		for k, key := range appendedKeys {
			d.keyLines[key] = []int{keyStart + k}
		}
		d.lines = append(d.lines, appended...)
		d.settingsEnd = len(d.lines)
		return
	}
	old := d.lines
	d.lines = append(append(old[:at:at], appended...), old[at:]...)
	d.settingsEnd += len(appended)
	for k, key := range appendedKeys {
		d.keyLines[key] = []int{at + k}
	}
}

// bytes 按检出编码/换行序列化；未知键、注释、空行全部原样。
func (d *iniDoc) bytes() []byte {
	return encodeINI(strings.Join(d.lines, d.nl)+d.nl, d.enc)
}

// templateDoc 复刻一份出厂模板（UTF-16 LE + BOM + CRLF，与软件自写文件同形）。
// 模板是内嵌 UTF-8 文本，parseINI 对它不可能报错（只有 UTF-16 长度不齐才报）。
func templateDoc() *iniDoc {
	d, _ := parseINI(iniTemplate)
	d.enc, d.nl = encUTF16LE, "\r\n"
	return d
}

// BuildINI 从默认出厂模板出发造一份完整 TaskbarTB.ini（新建文件路径用）。
// 与旧预留位的区别：这里产出的字节是真能生效的——键位、编码、换行都按实测样本。
func BuildINI(c Config) ([]byte, error) {
	c = c.normalize()
	if err := Validate(c); err != nil {
		return nil, fmt.Errorf("taskbartb: %w", err)
	}
	d := templateDoc()
	d.setConfig(c)
	return d.bytes(), nil
}

// ———— 键位表（顺序 = 实测 INI 里的书写顺序）————

type iniSpec struct {
	name  string
	read  func(*Config, string) // 宽松：解不动就保持当前（默认或前值）
	write func(Config) string
}

// iniSpecs 逐键给出读/写口径；`errors` 供 Validate 的错误哨使用。
var iniSpecs = explicitSpecs()

func explicitSpecs() []iniSpec {
	return []iniSpec{
		{"Mode", func(c *Config, v string) { c.Mode = atoiKeep(v, c.Mode) }, func(c Config) string { return strconv.Itoa(c.Mode) }},
		{"Color", func(c *Config, v string) { c.Color = parseColorKeep(v, c.Color) }, func(c Config) string { return c.Color }},
		{"Opacity", func(c *Config, v string) { c.Opacity = atoiKeep(v, c.Opacity) }, func(c Config) string { return strconv.Itoa(c.Opacity) }},
		{"MaximizedMode", func(c *Config, v string) { c.MaximizedMode = atoiKeep(v, c.MaximizedMode) }, func(c Config) string { return strconv.Itoa(c.MaximizedMode) }},
		{"MaximizedOpacity", func(c *Config, v string) { c.MaximizedOpacity = atoiKeep(v, c.MaximizedOpacity) }, func(c Config) string { return strconv.Itoa(c.MaximizedOpacity) }},
		{"MaximizedOverlap", func(c *Config, v string) { c.MaximizedOverlap = parseBoolKeep(v, c.MaximizedOverlap) }, func(c Config) string { return boolText(c.MaximizedOverlap) }},
		{"AutoReapply", func(c *Config, v string) { c.AutoReapply = parseBoolKeep(v, c.AutoReapply) }, func(c Config) string { return boolText(c.AutoReapply) }},
		{"PauseOnFullscreen", func(c *Config, v string) { c.PauseOnFullscreen = parseBoolKeep(v, c.PauseOnFullscreen) }, func(c Config) string { return boolText(c.PauseOnFullscreen) }},
		{"RestoreOnExit", func(c *Config, v string) { c.RestoreOnExit = parseBoolKeep(v, c.RestoreOnExit) }, func(c Config) string { return boolText(c.RestoreOnExit) }},
		{"Win11ModuleDisabled", func(c *Config, v string) { c.Win11ModuleDisabled = parseBoolKeep(v, c.Win11ModuleDisabled) }, func(c Config) string { return boolText(c.Win11ModuleDisabled) }},
		{"AutoWhiteText", func(c *Config, v string) { c.AutoWhiteText = parseBoolKeep(v, c.AutoWhiteText) }, func(c Config) string { return boolText(c.AutoWhiteText) }},
		{"TrayMode", func(c *Config, v string) { c.TrayMode = atoiKeep(v, c.TrayMode) }, func(c Config) string { return strconv.Itoa(c.TrayMode) }},
		{"TrayOpacity", func(c *Config, v string) { c.TrayOpacity = atoiKeep(v, c.TrayOpacity) }, func(c Config) string { return strconv.Itoa(c.TrayOpacity) }},
		{"TrayColor", func(c *Config, v string) { c.TrayColor = parseColorKeep(v, c.TrayColor) }, func(c Config) string { return c.TrayColor }},
		{"TaskbarOverflowFollow", func(c *Config, v string) { c.TaskbarOverflowFollow = parseBoolKeep(v, c.TaskbarOverflowFollow) }, func(c Config) string { return boolText(c.TaskbarOverflowFollow) }},
		{"QuickSettingsFollow", func(c *Config, v string) { c.QuickSettingsFollow = parseBoolKeep(v, c.QuickSettingsFollow) }, func(c Config) string { return boolText(c.QuickSettingsFollow) }},
		{"QuickSettingsWhiteText", func(c *Config, v string) { c.QuickSettingsWhiteText = parseBoolKeep(v, c.QuickSettingsWhiteText) }, func(c Config) string { return boolText(c.QuickSettingsWhiteText) }},
		{"PanelOverWindow", func(c *Config, v string) { c.PanelOverWindow = atoiKeep(v, c.PanelOverWindow) }, func(c Config) string { return strconv.Itoa(c.PanelOverWindow) }},
		{"Log", func(c *Config, v string) { c.Log = parseBoolKeep(v, c.Log) }, func(c Config) string { return boolText(c.Log) }},
		{"HideTrayIcon", func(c *Config, v string) { c.HideTrayIcon = parseBoolKeep(v, c.HideTrayIcon) }, func(c Config) string { return boolText(c.HideTrayIcon) }},
		{"StartMenuNormal", func(c *Config, v string) { c.StartMenuNormal = parseBoolKeep(v, c.StartMenuNormal) }, func(c Config) string { return boolText(c.StartMenuNormal) }},
	}
}

func atoiKeep(v string, keep int) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return keep
	}
	return n
}

func parseBoolKeep(v string, keep bool) bool {
	switch strings.TrimSpace(v) {
	case "1":
		return true
	case "0":
		return false
	}
	return keep
}

// parseColorKeep 规整为 `#RRGGBB`（大写十六进制）；形状不对就原样保住旧值。
func parseColorKeep(v, keep string) string {
	s := strings.ToUpper(strings.TrimSpace(v))
	if !strings.HasPrefix(s, "#") {
		s = "#" + s
	}
	if !validColor(s) {
		return keep
	}
	return s
}

func boolText(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// ———— 编码拆装（UTF-16 LE/BE + BOM / UTF-8，口径同实测样本）————

func decodeINI(data []byte) (string, int, error) {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		s, err := utf16Text(data[2:], binary.LittleEndian)
		return s, encUTF16LE, err
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		s, err := utf16Text(data[2:], binary.BigEndian)
		return s, encUTF16BE, err
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return string(data[3:]), encUTF8BOM, nil
	default:
		return string(data), encUTF8, nil
	}
}

func utf16Text(data []byte, order binary.ByteOrder) (string, error) {
	if len(data)%2 != 0 {
		return "", fmt.Errorf("taskbartb: UTF-16 内容长度不齐（%d 字节），不是可识别的 INI", len(data))
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		units = append(units, order.Uint16(data[i:]))
	}
	return string(utf16.Decode(units)), nil
}

func encodeINI(text string, enc int) []byte {
	switch enc {
	case encUTF16LE, encUTF16BE:
		var bom []byte
		var order binary.ByteOrder = binary.LittleEndian
		if enc == encUTF16BE {
			order = binary.BigEndian
			bom = []byte{0xFE, 0xFF}
		} else {
			bom = []byte{0xFF, 0xFE}
		}
		units := utf16.Encode([]rune(text))
		out := make([]byte, 2, 2+len(units)*2)
		copy(out, bom)
		for _, u := range units {
			var b [2]byte
			order.PutUint16(b[:], u)
			out = append(out, b[:]...)
		}
		return out
	case encUTF8BOM:
		return append([]byte{0xEF, 0xBB, 0xBF}, text...)
	default:
		return []byte(text)
	}
}
