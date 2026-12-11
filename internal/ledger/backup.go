package ledger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 本文件是**账本备份 / 恢复**（防丢）：账导出去，备份导回来。
//
// 为什么不干脆复制 state/guixu.json：
//  1. 账里的绝对路径指向**备份当时那台机器**；跨机/跨盘还原必须能重定位
//     ⇒ 快照里数据根之下的路径一律记成 `<root>/相对`，导入时按目标根展开；
//     根之外的外部路径（如旧 旧实现/旧实现的源目录）原样保留并如实点出
//     "新机器上可能不存在"，绝不假装映射成功（红线 A2）。
//  2. 导入不许吃掉现账 ⇒ **只补缺、不覆盖**：与现有账不一致的地方保留现有，
//     逐条列进冲突清单；默认只预览，显式 --apply 才写盘。
//
// 来源标注沿用 install-receipt 口径：每条接管记录的 kind / URL /
// ZipSHA256 / ExeSHA256 随账走全。导出时把 Kind 的空值显式化成 adopt
// （读侧口径本来如此，快照里不再靠推断）。

// BackupKind 是快照文件的身份字段（对不上就拒读，不猜）。
const BackupKind = "guixu-ledger-backup"

// LedgerBackupSchema 是当前快照的结构版本。
const LedgerBackupSchema = 1

// RootRef 是快照里"相对数据根"路径的前缀。
const RootRef = "<root>/"

// Backup 是一枚账本快照。Entries 复用 OwnEntry 的形状（单源），
// 唯一区别是 TakeoverRecord.FromDir 在快照里是便携形式。
type Backup struct {
	Kind   string `json:"kind"`
	Schema int    `json:"schema"`
	// CreatedAt 是快照时间（RFC3339）。
	CreatedAt string `json:"createdAt"`
	// SourceRoot 是备份时的数据根 —— 留给人看"这是哪台机器的账"；
	// 导入**不依赖**它（新机器上它多半不存在）。
	SourceRoot string               `json:"sourceRoot"`
	Entries    map[string]*OwnEntry `json:"entries"`
}

// ExportBackup 读归墟自己的账并造一枚可重定位的快照。
//
// 账本坏了（解析不了/schema 不对）就**拒绝导出**，不产出半份快照 ——
// 备份的意义恰恰是在账还好的时候留底。
func ExportBackup(root string) (*Backup, error) {
	if root == "" {
		return nil, fmt.Errorf("归墟数据根未指定")
	}
	led, err := ReadOwnLedger(root)
	if err != nil {
		return nil, err
	}
	b := &Backup{
		Kind:       BackupKind,
		Schema:     LedgerBackupSchema,
		CreatedAt:  time.Now().Format(time.RFC3339),
		SourceRoot: led.Root,
		Entries:    make(map[string]*OwnEntry, len(led.Entries)),
	}
	if b.SourceRoot == "" {
		b.SourceRoot = root
	}
	for id, e := range led.Entries {
		b.Entries[id] = portableEntry(root, e)
	}
	return b, nil
}

// portableEntry 把一条账复制成快照形态（根内路径换便携写法，Kind 显式化）。
func portableEntry(root string, e *OwnEntry) *OwnEntry {
	out := &OwnEntry{
		ActiveVersion: e.ActiveVersion,
		Versions:      append([]string(nil), e.Versions...),
		Notes:         append([]string(nil), e.Notes...),
	}
	if e.Takeovers != nil {
		out.Takeovers = make(map[string]TakeoverRecord, len(e.Takeovers))
		for v, rec := range e.Takeovers {
			if rec.Kind == "" {
				rec.Kind = KindAdopt
			}
			rec.FromDir = toPortablePath(root, rec.FromDir)
			out.Takeovers[v] = rec
		}
	}
	return out
}

// Save 原子落盘（先写 .writing 再改名，同 OwnLedger.Write 的规矩）。
func (b *Backup) Save(path string) error {
	if b == nil {
		return fmt.Errorf("快照为空，不写")
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化快照失败: %w", err)
	}
	data = append(data, '\n')
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("建输出目录失败: %w", err)
		}
	}
	tmp := path + ".writing"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("写快照临时文件失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写快照失败: %w", err)
	}
	return nil
}

// LoadBackup 读一枚快照。**损坏/身份不符/结构版本不对一律拒读**，
// 绝不折成空快照（把"没读出来"演成"那边没有账"是红线 A2 的病）。
func LoadBackup(path string) (*Backup, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读账本快照 %s 失败: %w", path, err)
	}
	var b Backup
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("账本快照 %s 已损坏（不是格式我认识的 json）: %w", path, err)
	}
	if b.Kind != BackupKind {
		return nil, fmt.Errorf("%s 不是归墟账本快照（kind=%q，应为 %q）", path, b.Kind, BackupKind)
	}
	if b.Schema != LedgerBackupSchema {
		return nil, fmt.Errorf("账本快照 %s 结构版本=%d，本程序认的是 %d", path, b.Schema, LedgerBackupSchema)
	}
	if b.Entries == nil {
		b.Entries = map[string]*OwnEntry{}
	}
	for id, e := range b.Entries {
		if e == nil {
			return nil, fmt.Errorf("账本快照 %s 条目 %q 为 null，拒读", path, id)
		}
		if strings.TrimSpace(id) == "" {
			return nil, fmt.Errorf("账本快照 %s 含空软件标识条目，拒读", path)
		}
	}
	return &b, nil
}

// ImportPlan 是一次"快照 → 现账"的差异清单（预览打的就是它）。
type ImportPlan struct {
	// AddIDs 是现账里整家没有、快照带回来的软件标识。
	AddIDs []string
	// AddVersions 是往已有条目里补的版本，形如 id@版本。
	AddVersions []string
	// AddTakeovers 是往已有条目里补的来源记录，形如 id@版本。
	AddTakeovers []string
	// FillActive 是现账生效版本为空、快照有值时的补空，形如 id→版本。
	FillActive []string
	// AddNotes 是补进去的说明条数所在的家。
	AddNotes []string
	// Conflicts 是快照与现账不一致之处 —— **保留现账，永不覆盖**。
	Conflicts []string
	// External 是原样保留的旧机外部路径（根之外），形如 id@版本: 路径。
	External []string
}

// NothingToDo 判断这份计划没有任何可补的缺口（冲突不算缺口）。
func (p *ImportPlan) NothingToDo() bool {
	return len(p.AddIDs) == 0 && len(p.AddVersions) == 0 &&
		len(p.AddTakeovers) == 0 && len(p.FillActive) == 0 && len(p.AddNotes) == 0
}

// Lines 把计划排成给人看的行（计数在这里算好，上层不自己数）。
func (p *ImportPlan) Lines() []string {
	var out []string
	add := func(label string, items []string) {
		if len(items) == 0 {
			return
		}
		out = append(out, fmt.Sprintf("%s %d 条：%s", label, len(items), strings.Join(items, "、")))
	}
	add("新增家", p.AddIDs)
	add("补版本", p.AddVersions)
	add("补来源记录", p.AddTakeovers)
	add("补生效版本", p.FillActive)
	add("补说明", p.AddNotes)
	if len(p.Conflicts) > 0 {
		out = append(out, fmt.Sprintf("冲突 %d 条（保留现有账，不覆盖）：", len(p.Conflicts)))
		for _, c := range p.Conflicts {
			out = append(out, "  · "+c)
		}
	}
	if len(p.External) > 0 {
		out = append(out, fmt.Sprintf("旧机外部路径 %d 条（原样保留，新机器上可能不存在）：", len(p.External)))
		for _, x := range p.External {
			out = append(out, "  · "+x)
		}
	}
	if p.NothingToDo() && len(p.Conflicts) == 0 && len(p.External) == 0 {
		out = append(out, "现有账与快照一致，没有要补的。")
	}
	return out
}

// ApplyBackup 把快照**补缺式**地并进 book（就地改，不覆盖已有值）。
//
// 预览与执行共用这一个函数：预览时传一份现账的副本即可 ——
// 差异口径只有一处，不许预览一套、写盘另一套。
// book.Root 若为空则填 destRoot（保证 own-ledger-truth 第 4 条查得住）。
func ApplyBackup(b *Backup, book *OwnLedger, destRoot string) (*ImportPlan, error) {
	if b == nil {
		return nil, fmt.Errorf("快照为空，不导入")
	}
	if b.Kind != BackupKind || b.Schema != LedgerBackupSchema {
		return nil, fmt.Errorf("快照身份或结构版本不符（kind=%q schema=%d），拒读", b.Kind, b.Schema)
	}
	if book == nil {
		return nil, fmt.Errorf("归墟自己的账为空，不恢复")
	}
	if destRoot == "" {
		return nil, fmt.Errorf("归墟数据根未指定")
	}
	if book.Entries == nil {
		book.Entries = map[string]*OwnEntry{}
	}
	plan := &ImportPlan{}
	ids := make([]string, 0, len(b.Entries))
	for id := range b.Entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		src := b.Entries[id]
		if src == nil {
			return nil, fmt.Errorf("快照条目 %q 为 null，拒读", id)
		}
		restored, external := restoreEntry(destRoot, id, src)
		cur, exists := book.Entries[id]
		if !exists || cur == nil {
			book.Entries[id] = restored
			plan.AddIDs = append(plan.AddIDs, id)
			plan.External = append(plan.External, external...)
			continue
		}
		if cur.Takeovers == nil {
			cur.Takeovers = map[string]TakeoverRecord{}
		}
		for _, v := range restored.Versions {
			if !containsStr(cur.Versions, v) {
				cur.Versions = append(cur.Versions, v)
				plan.AddVersions = append(plan.AddVersions, id+"@"+v)
			}
		}
		sort.Strings(cur.Versions)
		tvs := make([]string, 0, len(restored.Takeovers))
		for v := range restored.Takeovers {
			tvs = append(tvs, v)
		}
		sort.Strings(tvs)
		for _, v := range tvs {
			rec := restored.Takeovers[v]
			known, has := cur.Takeovers[v]
			switch {
			case !has:
				cur.Takeovers[v] = rec
				plan.AddTakeovers = append(plan.AddTakeovers, id+"@"+v)
				for _, x := range external {
					if strings.HasPrefix(x, id+"@"+v+":") {
						plan.External = append(plan.External, x)
					}
				}
			case known != rec:
				plan.Conflicts = append(plan.Conflicts,
					fmt.Sprintf("%s@%s：来源记录与现有账不一致，保留现有", id, v))
			}
		}
		switch {
		case cur.ActiveVersion == "" && restored.ActiveVersion != "":
			cur.ActiveVersion = restored.ActiveVersion
			plan.FillActive = append(plan.FillActive, id+"→"+restored.ActiveVersion)
		case cur.ActiveVersion != "" && restored.ActiveVersion != "" &&
			cur.ActiveVersion != restored.ActiveVersion:
			plan.Conflicts = append(plan.Conflicts,
				fmt.Sprintf("%s：生效版本现有 %s、快照 %s，保留现有", id, cur.ActiveVersion, restored.ActiveVersion))
		}
		for _, n := range restored.Notes {
			before := len(cur.Notes)
			cur.Notes = appendNote(cur.Notes, n)
			if len(cur.Notes) > before {
				plan.AddNotes = append(plan.AddNotes, id)
			}
		}
	}
	if book.Root == "" {
		book.Root = destRoot
	}
	return plan, nil
}

// restoreEntry 把快照条目展开回目标根下的账本形态，并列出外部路径。
func restoreEntry(destRoot, id string, src *OwnEntry) (*OwnEntry, []string) {
	out := &OwnEntry{
		ActiveVersion: src.ActiveVersion,
		Versions:      append([]string(nil), src.Versions...),
		Notes:         append([]string(nil), src.Notes...),
	}
	var external []string
	if src.Takeovers != nil {
		out.Takeovers = make(map[string]TakeoverRecord, len(src.Takeovers))
		for v, rec := range src.Takeovers {
			if rec.FromDir != "" && !strings.HasPrefix(rec.FromDir, RootRef) {
				external = append(external, fmt.Sprintf("%s@%s: %s", id, v, rec.FromDir))
			}
			rec.FromDir = fromPortablePath(destRoot, rec.FromDir)
			out.Takeovers[v] = rec
		}
		sort.Strings(external)
	}
	return out, external
}

// ReceiptGaps 按 install-receipt 口径点出快照里的缺口：
// fetch 记录缺官方摘要（ZipSHA256）就明说 —— 备份要能回答"当初装的是什么"。
func (b *Backup) ReceiptGaps() []string {
	var out []string
	for id, e := range b.Entries {
		if e == nil {
			continue
		}
		for _, v := range sortedTakeoverVersions(e) {
			rec := e.Takeovers[v]
			if rec.Kind == KindFetch && rec.ZipSHA256 == "" {
				out = append(out, fmt.Sprintf("%s@%s：fetch 记录缺官方摘要 ZipSHA256", id, v))
			}
		}
	}
	sort.Strings(out)
	return out
}

func sortedTakeoverVersions(e *OwnEntry) []string {
	out := make([]string, 0, len(e.Takeovers))
	for v := range e.Takeovers {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// Counts 返回快照的家数与版本记录数（口径单源，上层不自己数）。
func (b *Backup) Counts() (houses, takeovers int) {
	for _, e := range b.Entries {
		if e == nil {
			continue
		}
		houses++
		takeovers += len(e.Takeovers)
	}
	return
}

// DetailLines 一家一行：版本数、生效认定、来源构成（fetch/adopt 各几条）。
func (b *Backup) DetailLines() []string {
	ids := make([]string, 0, len(b.Entries))
	for id := range b.Entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		e := b.Entries[id]
		if e == nil {
			continue
		}
		fetch, adopt := 0, 0
		for _, rec := range e.Takeovers {
			if rec.Kind == KindFetch {
				fetch++
			} else {
				adopt++
			}
		}
		active := "生效未认定"
		if e.ActiveVersion != "" {
			active = "生效 " + e.ActiveVersion
		}
		out = append(out, fmt.Sprintf("%s：%d 版 · %s · 来源 fetch %d / adopt %d",
			id, len(e.Versions), active, fetch, adopt))
	}
	return out
}

// CloneOwnLedger 复制整本账：预览走副本，写盘走真账 ——
// 合并口径只许有一处（ApplyBackup），不许预览一套、执行另一套。
func CloneOwnLedger(l *OwnLedger) *OwnLedger {
	out := &OwnLedger{Schema: l.Schema, Root: l.Root, Entries: make(map[string]*OwnEntry, len(l.Entries))}
	for id, e := range l.Entries {
		if e == nil {
			out.Entries[id] = nil
			continue
		}
		out.Entries[id] = cloneOwnEntry(e)
	}
	return out
}

func cloneOwnEntry(e *OwnEntry) *OwnEntry {
	c := &OwnEntry{
		ActiveVersion: e.ActiveVersion,
		Versions:      append([]string(nil), e.Versions...),
		Notes:         append([]string(nil), e.Notes...),
	}
	if e.Takeovers != nil {
		c.Takeovers = make(map[string]TakeoverRecord, len(e.Takeovers))
		for v, r := range e.Takeovers {
			c.Takeovers[v] = r
		}
	}
	return c
}

// toPortablePath 把 root 之下的绝对路径换成 `<root>/相对`；根外原样。
func toPortablePath(root, p string) string {
	if p == "" {
		return ""
	}
	if rel, ok := relUnderRoot(root, p); ok {
		return RootRef + filepath.ToSlash(rel)
	}
	return p
}

// fromPortablePath 是反向展开（不带前缀的原样返回）。
func fromPortablePath(destRoot, s string) string {
	if !strings.HasPrefix(s, RootRef) {
		return s
	}
	return filepath.Join(destRoot, filepath.FromSlash(strings.TrimPrefix(s, RootRef)))
}

// relUnderRoot 判断 p 是否在 root 之下（Windows 大小写不敏感是实测口径）。
func relUnderRoot(root, p string) (string, bool) {
	r, x := filepath.Clean(root), filepath.Clean(p)
	if len(x) <= len(r) {
		return "", false
	}
	if !strings.EqualFold(x[:len(r)], r) {
		return "", false
	}
	if x[len(r)] != '\\' && x[len(r)] != '/' {
		return "", false
	}
	return x[len(r)+1:], true
}

// containsStr 判字符串切片。
func containsStr(in []string, s string) bool {
	for _, x := range in {
		if x == s {
			return true
		}
	}
	return false
}
