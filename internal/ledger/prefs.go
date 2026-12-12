package ledger

// 本文件是**归墟自己的偏好**（<root>/state/prefs.json）。
//
// 为什么单独一枚文件而不是塞进账本 guixu.json：
// 账本是**事实**（哪家落了什么位、凭据是什么），偏好是**决定**（用什么配色、
// 开不开通知、哪些组是展开的）。两者混写，改一次主题就要重写整枚账，
// 而接管到一半崩了就留下一枚被主题动过的账 —— 两类东西的原子性完全不同。
//
// 字段一律**不含任何具体软件名**：偏好是界面自己的事，
// 换一家、少一家都不该改结构（名单里存的是 spec 的 ID，不是名字）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// PrefsSchema 是偏好文件的结构版本。
const PrefsSchema = 1

// 配色三档的取值（**单源**：落盘的字符串、界面的分段、装配层翻译成
// PageConfig 的三处都取这里的常量，谁都不许自己拼一份）。
const (
	ThemeLight  = "light"
	ThemeDark   = "dark"
	ThemeSystem = "system"
)

// DefaultTheme 是没写过偏好时的档位。
//
// 选"跟随系统"而不是硬编一档：归墟不改系统主题（设置页页头那句边界声明），
// 但跟着系统走既不是改它、也不需要机主先做一次选择。
const DefaultTheme = ThemeSystem

// DefaultNotify 默认关通知。
//
// 未经机主点过开关就弹系统通知，等于替机主改了整台机器的打扰行为。
const DefaultNotify = false

// Themes 是配色三档的**显示顺序**（界面照它画分段控件）。
var Themes = []string{ThemeLight, ThemeDark, ThemeSystem}

// NormalizeTheme 把任意输入折到三档之一：认得的原样返回，认不出的回落到默认档。
//
// 为什么需要它：偏好文件是人也能改的，写进一个 `"浅色"` 或空串时
// 界面不该画出一段谁都没选中的分段（那会显示成"没选"，而实际是**读歪了**）。
func NormalizeTheme(theme string) string {
	for _, t := range Themes {
		if t == theme {
			return t
		}
	}
	return DefaultTheme
}

// ThemeLabel 把档位翻成给人看的一句话（界面与装配层共用一份）。
func ThemeLabel(theme string) string {
	switch NormalizeTheme(theme) {
	case ThemeLight:
		return "浅色"
	case ThemeDark:
		return "深色"
	default:
		return "跟随系统"
	}
}

// Prefs 是归墟自己的偏好。
//
// 四个字段各自的含义写在字段上，别处不许再发明第五种取值口径。
type Prefs struct {
	// Schema 是结构版本（写盘时由本包填，读盘时对不上就报错）。
	Schema int `json:"schema,omitempty"`
	// Theme 是配色档位：light / dark / system。
	Theme  string `json:"theme"`
	Accent string `json:"accent,omitempty"`
	Font   string `json:"font,omitempty"`
	// Notify 是"任务到终态发系统通知"的开关。
	Notify           bool `json:"notify"`
	CloseToTray      bool `json:"closeToTray,omitempty"`
	LogRetentionDays int  `json:"logRetentionDays,omitempty"`
	// NavOpenGroups 是侧栏里**处于展开态**的分组名（折叠状态持久化）。
	NavOpenGroups []string `json:"navOpenGroups,omitempty"`
	// AskBeforeKill 是**勾过"不再询问"**的名单：列在这里的 ID 下次强杀不再弹确认框，
	// 不在这里的一律照问（默认空表 = 每次都问，这是安全的一侧）。
	// 恢复询问 = 把它从名单里摘掉（SetAskBeforeKill(id, true)）。
	//
	// 存的是 spec 的 ID（数据），不是任何软件的中文名 —— 界面按 ID 找 spec 再显示。
	AskBeforeKill []string `json:"askBeforeKill,omitempty"`
}

// DefaultPrefs 造一枚默认偏好（不落盘）。
func DefaultPrefs() *Prefs {
	// 关窗留托盘是托盘程序的本职（机主裁定 2026-12-12）：默认开，
	// 设置 → 常规偏好 里可关回"关窗即退"。
	return &Prefs{Schema: PrefsSchema, Theme: DefaultTheme, Accent: "teal", Font: "plain", Notify: DefaultNotify, CloseToTray: true}
}

// PrefsPath 返回偏好文件的路径。
func PrefsPath(root string) string {
	return filepath.Join(root, "state", "prefs.json")
}

// ReadPrefs 读归墟自己的偏好。
//
// **文件不存在 = 默认值 + err=nil** —— "还没改过任何设置"是合法状态，
// 把它当失败会让上层以为偏好坏了（与 ReadOwnLedger 同一条口径）。
//
// **读得出文件但解析不了 = 报错**，绝不折成默认值：
// 那等于把"我不知道机主选了什么"演成"机主选的是默认"（红线 A2）。
func ReadPrefs(root string) (*Prefs, error) {
	path := PrefsPath(root)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultPrefs(), nil
		}
		return nil, fmt.Errorf("读偏好 %s 失败: %w", path, err)
	}
	// 先铺默认再覆盖解码：旧文件没有 closeToTray 键时，零值 false 会把
	// "默认留托盘"吃回去——缺键必须跟 DefaultPrefs 同口径。
	p := *DefaultPrefs()
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("偏好 %s 解析失败（不是格式我认识的 json）: %w", path, err)
	}
	// schema=0 是**没有这个字段**的早期/手写文件，按当前版本解释；
	// 写着一个本程序不认的版本号才是真对不上（不许拿新结构去读旧文件猜字段）。
	if p.Schema != 0 && p.Schema != PrefsSchema {
		return nil, fmt.Errorf("偏好 %s 结构版本=%d，本程序认的是 %d", path, p.Schema, PrefsSchema)
	}
	p.Schema = PrefsSchema
	p.Theme = NormalizeTheme(p.Theme)
	p.normalizeAppearance()
	return &p, nil
}

// Write 落盘（先写临时文件再改名，**不留 .writing 残骸**）。
//
// 与账本同一条理由（红线 B2）：写一半崩了不能留下半枚偏好，
// 旧实现现场那些 `.migrated` / `.removing-<ts>` 就是这种中间态的化石。
func (p *Prefs) Write(root string) error {
	if p == nil {
		return fmt.Errorf("偏好为空，不写")
	}
	p.Schema = PrefsSchema
	p.Theme = NormalizeTheme(p.Theme)
	p.normalizeAppearance()
	dir := filepath.Join(root, "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("建 state 目录失败: %w", err)
	}
	final := PrefsPath(root)
	tmp := final + ".writing"
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化偏好失败: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写临时偏好文件失败: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("替换偏好失败: %w", err)
	}
	return nil
}

// IsNavOpen 某个侧栏分组现在是否展开。
func (p *Prefs) IsNavOpen(group string) bool { return p != nil && hasString(p.NavOpenGroups, group) }

// SetNavOpen 记录/抹掉一个分组的展开态（去重，重复展开不会越写越长）。
func (p *Prefs) SetNavOpen(group string, open bool) {
	if p == nil || group == "" {
		return
	}
	p.NavOpenGroups = setString(p.NavOpenGroups, group, open)
}

// AsksBeforeKill 这家是否还要弹强杀确认框（不在豁免名单里就是要问）。
func (p *Prefs) AsksBeforeKill(id string) bool { return p == nil || !hasString(p.AskBeforeKill, id) }

// SetAskBeforeKill 改一家的"不再询问"态（ask=false 表示勾了不再问）。
func (p *Prefs) SetAskBeforeKill(id string, ask bool) {
	if p == nil || id == "" {
		return
	}
	p.AskBeforeKill = setString(p.AskBeforeKill, id, !ask)
}

// hasString 列表里有没有这个值。
func hasString(in []string, s string) bool {
	for _, v := range in {
		if v == s {
			return true
		}
	}
	return false
}

// setString 把值加上（on=true）或摘掉（on=false），保持原顺序、去重。
func setString(in []string, s string, on bool) []string {
	found := hasString(in, s)
	switch {
	case on && !found:
		return append(append([]string(nil), in...), s)
	case !on && found:
		out := make([]string, 0, len(in))
		for _, v := range in {
			if v != s {
				out = append(out, v)
			}
		}
		return out
	}
	return in
}

func (p *Prefs) normalizeAppearance() {
	switch p.Accent {
	case "sky", "iris", "jade", "onyx", "cinnabar", "amber", "slate":
	default:
		p.Accent = "teal"
	}
	// 字体键的选项表在 internal/ui/appearance.go（fontOptions）：这里只认键，
	// 野值与已删除的随附等宽字体 "mono" 一样落回系统默认。
	switch p.Font {
	case "plain", "yahei", "segoe", "dengxian", "songti", "heiti", "consolas":
	default:
		p.Font = "plain"
	}
}
