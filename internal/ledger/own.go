package ledger

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"guixu/internal/dataroot"
)

// 本文件是**归墟自己的账**。
//
// 为什么必须有自己的账：主界面与引擎的每一步（起停、切版、卸载、体检）
// 都要问"这家现在在哪一版、凭什么可信"。这枚账由归墟**自己写**，
// 不依赖任何外部工具的存在；接管动作往里写，界面从它读。
//
// # 账的边界
//
//	state/guixu.json     归墟**自己的**账，自己落位/导入的才在里面，是唯一事实源
//
// 自己的账里出现指向外部工具数据根的路径是**违规**
// （判据 internal/gates 的 own-ledger-roots 卡这条）。

// OwnLedgerSchema 是当前账本结构版本。
const OwnLedgerSchema = 1

// TakeoverRecord 记一次落位的凭据（两种来源共用一个形状）。
//
// 为什么每个版本都要留这条：将来对账要能回答"这个目录是谁、什么时候、
// 从哪儿来的、来的时候字节数与摘要是什么"。
// 没有这条，"账上记了、磁盘上的东西被换过"就只能靠人肉发现（红线 B5），
// 而 airsnip 这类软件**上游会自己覆盖托管 exe**（spec 的 SelfUpdateConflicts 位）——
// 不留自哈希，永远说不出"现在这个 exe 还是不是当初装的那个"。
type TakeoverRecord struct {
	// Kind 是来源：fetch（归墟自己从上游装的）/ adopt（从盘上已有副本搬的）。
	//
	// 空值按 adopt 解释 —— 这个字段是后加的，早先的记录里没有。
	Kind string `json:"kind,omitempty"`
	// FromDir 是搬过来时的源目录（仅 adopt 有；fetch 时为空）。
	FromDir string `json:"fromDir,omitempty"`
	// Tag 是上游发布标签（仅 fetch 有，形如 v1.1.2）。
	Tag string `json:"tag,omitempty"`
	// Asset 是取数用的资产文件名（仅 fetch 有）。
	Asset string `json:"asset,omitempty"`
	// URL 是资产的直连地址（留痕：出了问题能追溯到到底从哪儿下的）。
	URL string `json:"url,omitempty"`
	// ZipSHA256 是**上游官方摘要**（fetch 必填 —— 判据 install-receipt 卡这条）。
	// MD5OnlyDigest 特例家例外：上游从不发 SHA-256，这里记的是**下载实测**的
	// SHA-256（官方值走 UpstreamDigest，复核比对认它）。
	ZipSHA256 string `json:"zipSha256,omitempty"`
	// UpstreamDigest 是带算法前缀的官方摘要原文（仅弱摘要特例家用，如 "md5:8b…"）；
	// 默认家留空——它们的官方摘要就是 ZipSHA256。
	UpstreamDigest string `json:"upstreamDigest,omitempty"`
	// ExeSHA256 是落位后主程序的自哈希（用来日后识别"被上游自更新覆盖过"）。
	ExeSHA256 string `json:"exeSha256,omitempty"`
	// Files 是落位的文件数。
	Files int `json:"files"`
	// Bytes 是落位的总字节数。
	Bytes int64 `json:"bytes"`
	// At 是落位时间（RFC3339，带本地时区）。
	At string `json:"at"`
}

// KindFetch / KindAdopt 是落位来源的两个取值（单源，别处不许自己拼字符串）。
const (
	KindFetch = "fetch"
	KindAdopt = "adopt"
)

// OwnEntry 是归墟自己账里的一家软件。
type OwnEntry struct {
	// ActiveVersion 是归墟认定的生效版本；空 = 已接管但没有生效版（待裁）。
	ActiveVersion string `json:"activeVersion,omitempty"`
	// Versions 是已落到归墟自己根下的版本（**不是"装过的所有版本"**）。
	Versions []string `json:"versions,omitempty"`
	// Takeovers 按版本号记每次接管的凭据。
	Takeovers map[string]TakeoverRecord `json:"takeovers,omitempty"`
	// Notes 是留给人的说明（例如"生效版本待机主裁定"）。
	Notes []string `json:"notes,omitempty"`
}

// OwnLedger 是归墟自己那份账的全文。
type OwnLedger struct {
	Schema int `json:"schema"`
	// Root 是写这枚账时用的数据根 —— 存进来是为了让"账指向自己的家"可被判据查出。
	Root    string               `json:"root"`
	Entries map[string]*OwnEntry `json:"entries"`
}

// OwnLedgerPath 返回归墟自己账本的路径。
func OwnLedgerPath(root string) string {
	return filepath.Join(root, "state", "guixu.json")
}

// NewOwnLedger 造一枚空账。
func NewOwnLedger(root string) *OwnLedger {
	return &OwnLedger{Schema: OwnLedgerSchema, Root: root, Entries: map[string]*OwnEntry{}}
}

// ReadOwnLedger 读归墟自己的账。
//
// **文件不存在返回空账而不是错误** —— "还没接管过任何一家"是合法状态，
// 把它当失败会让上层以为账坏了。读得出文件但解析不了才是错误（红线 A2）。
func ReadOwnLedger(root string) (*OwnLedger, error) {
	path := OwnLedgerPath(root)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewOwnLedger(root), nil
		}
		return nil, fmt.Errorf("读归墟自己的账 %s 失败: %w", path, err)
	}
	var led OwnLedger
	if err := json.Unmarshal(data, &led); err != nil {
		return nil, fmt.Errorf("归墟自己的账 %s 解析失败（不是格式我认识的 json）: %w", path, err)
	}
	if led.Schema != OwnLedgerSchema {
		return nil, fmt.Errorf("归墟自己的账 %s 结构版本=%d，本程序认的是 %d",
			path, led.Schema, OwnLedgerSchema)
	}
	if led.Entries == nil {
		led.Entries = map[string]*OwnEntry{}
	}
	for id, entry := range led.Entries {
		if entry == nil {
			return nil, fmt.Errorf("归墟自己的账 %s 条目 %q 为 null，无法核对落位", path, id)
		}
	}
	return &led, nil
}

// Write 落盘（先写临时文件再改名）。
//
// **为什么必须原子**：接管到一半崩了，不能留下半枚账 ——
// 现场常有 `memo.json.migrated` 这类改名残骸（扫目录时必须跳过），
// 旧实现现场有 `.removing-<时间戳>` 的空目录。归墟不留这种中间态（红线 B2）。
func (l *OwnLedger) Write(root string) error {
	if l == nil {
		return fmt.Errorf("账本为空，不写")
	}
	l.Schema = OwnLedgerSchema
	if l.Root == "" {
		l.Root = root
	}
	if l.Entries == nil {
		l.Entries = map[string]*OwnEntry{}
	}
	dir := filepath.Join(root, "state")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("建 state 目录失败: %w", err)
	}
	final := OwnLedgerPath(root)
	tmp := final + ".writing"
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化失败: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("写临时账本失败: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		// 改名失败就**把临时文件删掉**，不许留残骸。
		_ = os.Remove(tmp)
		return fmt.Errorf("替换账本失败: %w", err)
	}
	return nil
}

// Entry 取出（或新建）某家的一条账。
func (l *OwnLedger) Entry(id string) *OwnEntry {
	if l.Entries == nil {
		l.Entries = map[string]*OwnEntry{}
	}
	e, ok := l.Entries[id]
	if !ok {
		e = &OwnEntry{Takeovers: map[string]TakeoverRecord{}}
		l.Entries[id] = e
	}
	if e.Takeovers == nil {
		e.Takeovers = map[string]TakeoverRecord{}
	}
	return e
}

// RecordTakeover 登记一次接管：加版本、写凭据。
//
// **不动 ActiveVersion** —— 生效版本是决定，不是副作用：
// 搬一份新版进来不等于"以后都用它"（airsnip 的生效版本就还待机主裁定）。
func (l *OwnLedger) RecordTakeover(id, version string, rec TakeoverRecord) {
	e := l.Entry(id)
	if rec.At == "" {
		rec.At = time.Now().Format(time.RFC3339)
	}
	if rec.Kind == "" {
		rec.Kind = KindAdopt
	}
	e.Takeovers[version] = rec
	for _, v := range e.Versions {
		if v == version {
			return
		}
	}
	e.Versions = append(e.Versions, version)
	sort.Strings(e.Versions)
}

// RecordInstall 记一次**归墟自己从上游取数装的**落位（fetch）。
func (l *OwnLedger) RecordInstall(id, version string, rec TakeoverRecord) {
	rec.Kind = KindFetch
	l.RecordTakeover(id, version, rec)
}

// NoteList 是 nil 安全地取说明列表（界面直接调，不必自己判空）。
func (e *OwnEntry) NoteList() []string {
	if e == nil {
		return nil
	}
	return e.Notes
}

// KindOf 返回某版落位的来源；老记录没写 Kind 时按 adopt 解释。
func (e *OwnEntry) KindOf(version string) string {
	rec, ok := e.Takeovers[version]
	if !ok {
		return ""
	}
	if rec.Kind == "" {
		return KindAdopt
	}
	return rec.Kind
}

// SetActive 认定生效版本，并说明为什么。
//
// 版本不在已接管清单里时**报错**，不静默写进去 ——
// "账上生效版本磁盘上却没有"正是旧实现那枚 `.lnk` 死链的同类病（红线 B5）。
func (l *OwnLedger) SetActive(id, version, why string) error {
	e := l.Entry(id)
	found := false
	for _, v := range e.Versions {
		if v == version {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("版本 %s 尚未接管进归墟（已接管：%s），不能设为生效",
			version, strings.Join(e.Versions, ", "))
	}
	e.ActiveVersion = version
	if why != "" {
		e.Notes = appendNote(e.Notes, "生效 "+version+"："+why)
	}
	return nil
}

// appendNote 追加一条说明（去重，避免反复写同一句撑大账本）。
func appendNote(in []string, s string) []string {
	for _, x := range in {
		if x == s {
			return in
		}
	}
	return append(in, s)
}

// InstalledHere 判断某家某版是否真在归墟自己的根下（**以现场为准**）。
//
// 账上说"接过了"而目录不在，就是漂移；这里给上层一条能直接问的口径。
func InstalledHere(root, id, version string) bool {
	st, err := os.Stat(dataroot.VersionDirIn(root, id, version))
	return err == nil && st.IsDir()
}

// DriftOwn 列出归墟自己账里"账有、盘上没有"的条目（不含"盘有、账没有"）。
func DriftOwn(root string) ([]string, error) {
	led, err := ReadOwnLedger(root)
	if err != nil {
		return nil, err
	}
	var out []string
	ids := make([]string, 0, len(led.Entries))
	for id := range led.Entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := led.Entries[id]
		for _, v := range e.Versions {
			if !InstalledHere(root, id, v) {
				out = append(out, fmt.Sprintf("%s %s：账上记着已接管，但 %s 不在盘上",
					id, v, dataroot.VersionDirIn(root, id, v)))
			}
		}
		if e.ActiveVersion != "" && !InstalledHere(root, id, e.ActiveVersion) {
			out = append(out, fmt.Sprintf("%s：生效版本 %s 在盘上没有", id, e.ActiveVersion))
		}
	}
	return out, nil
}
