package hotkey

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// ErrConflict 表示组合键已被别的模块占用。
//
// **冲突必须显式报错，不许静默让后者覆盖前者** —— 静默覆盖会让两个模块
// 都以为按键是自己的，最后谁响应说不清；调用方拿到这个错才可以在设置页
// 提示"该键已被 X 占用"。
var ErrConflict = errors.New("hotkey: 组合键冲突")

// ErrInvalidCombo 表示组合键本身不合法（缺修饰键、只有修饰键、未知按键…）。
var ErrInvalidCombo = errors.New("hotkey: 组合键不合法")

// ErrInvalidOwner 表示申请方标识为空。
var ErrInvalidOwner = errors.New("hotkey: 申请方不能为空")

// ErrNotFound 表示该组合键（或该申请方名下）没有注册记录。
var ErrNotFound = errors.New("hotkey: 未注册")

// ConflictError 是冲突错误的具体形态，带上"谁占着"与"为什么占着"。
type ConflictError struct {
	// Combo 是被占用的组合键（已规范化）。
	Combo Combo
	// Owner 是占着它的申请方。
	Owner string
	// Desc 是占着它的那条说明文字。
	Desc string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("组合键 %s 已被 %q 占用（%s）", e.Combo, e.Owner, e.Desc)
}

// Unwrap 让 errors.Is(err, ErrConflict) 成立。
func (e *ConflictError) Unwrap() error { return ErrConflict }

// Binding 是一条已注册的热键。
type Binding struct {
	// Owner 是申请方标识（模块/功能名，如 "search"、"quicklook"）。
	Owner string `json:"owner"`
	// Combo 是规范化后的组合键。
	Combo Combo `json:"combo"`
	// Desc 是说明文字（设置页与托盘展示用）。
	Desc string `json:"desc"`
	// Action 是触发回调，可为空（纯占位/尚未接线）。
	Action func() `json:"-"`
}

// Delegate 是**平台层的真注册委托**（本包自定的窄接口）。
//
// 边界（重要）：本包只做**注册表与冲突检测**（纯逻辑、进程内），
// **不去操作系统注册全局热键**。真注册由平台层（internal/platform/windows）
// 提供，引擎侧通过委托接入：把平台实现适配成 Delegate 交给
// NewWithDelegate 即可，平台层的具体 API 不由本包规定。
//
// 本包对委托的要求只有两条：
//  1. RegisterHotkey 失败时必须返回错误（被系统或其他程序占用要如实报）；
//  2. 委托实现不得反向调用本注册表（会自锁）。
type Delegate interface {
	// RegisterHotkey 请求平台层真注册该组合键。
	// 已被系统或其他程序占用时返回错误。
	RegisterHotkey(combo Combo) error
	// UnregisterHotkey 请求平台层真注销该组合键。
	UnregisterHotkey(combo Combo) error
}

// Registry 是**全仓唯一的热键表**。
//
// 全仓只许有这张表：模块向它申请键位，不许各自去操作系统抢键
// （归墟只有一张表：模块不许各自去操作系统抢键）。
//
// 并发安全：模块可在任意 goroutine 申请/释放，注册表内部用读写锁串行化。
type Registry struct {
	mu       sync.RWMutex
	delegate Delegate
	// byCombo 是组合键 → 注册记录。
	byCombo map[Combo]*Binding
	// byOwner 是申请方 → 它持有的组合键集合。
	byOwner map[string]map[Combo]struct{}
}

// New 造一张空的热键表（不带平台委托 —— 只做表内逻辑）。
func New() *Registry {
	return &Registry{
		byCombo: make(map[Combo]*Binding),
		byOwner: make(map[string]map[Combo]struct{}),
	}
}

// NewWithDelegate 造一张热键表，并把真注册委托给平台层。
func NewWithDelegate(d Delegate) *Registry {
	r := New()
	r.delegate = d
	return r
}

var (
	defaultOnce sync.Once
	defaultReg  *Registry
)

// Default 是**全仓默认的那一张表**（进程内单例）。
//
// 装配根（internal/app）建它一次并往下传；测试与工具可用 New() 造独立的表。
func Default() *Registry {
	defaultOnce.Do(func() { defaultReg = New() })
	return defaultReg
}

// Register 申请一个热键。
//
// owner 是申请方标识（模块/功能名）；combo 是组合键（写法随意，见 Parse）；
// desc 是说明文字（空则用 owner 顶上，保证设置页与托盘永远有一行可读的字）。
//
// 返回 ErrConflict 表示该组合键已被占用 —— **占着的那条记录原样保留，
// 不会被这次申请顶掉**。
func (r *Registry) Register(owner, combo, desc string) error {
	return r.RegisterAction(owner, combo, desc, nil)
}

// RegisterAction 与 Register 相同，但附带触发回调。
func (r *Registry) RegisterAction(owner, combo, desc string, action func()) error {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return fmt.Errorf("%w: 申请方不能为空", ErrInvalidOwner)
	}
	c, err := Parse(combo)
	if err != nil {
		return err
	}
	if strings.TrimSpace(desc) == "" {
		desc = owner
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// 冲突检查**先于**一切写动作：占着的那条记录一根汗毛都不许动。
	if prev, ok := r.byCombo[c]; ok {
		return &ConflictError{Combo: c, Owner: prev.Owner, Desc: prev.Desc}
	}
	// 平台层真注册失败 ⇒ 这次申请**没成立**，表里不留半条记录。
	if r.delegate != nil {
		if err := r.delegate.RegisterHotkey(c); err != nil {
			return fmt.Errorf("热键 %s 真注册失败：%w", c, err)
		}
	}
	b := &Binding{Owner: owner, Combo: c, Desc: desc, Action: action}
	r.byCombo[c] = b
	if r.byOwner[owner] == nil {
		r.byOwner[owner] = make(map[Combo]struct{})
	}
	r.byOwner[owner][c] = struct{}{}
	return nil
}

// Unregister 释放该申请方名下的**全部**热键（模块停用/退出时调用）。
//
// 幂等：名下本来没有热键也返回 nil（退出路径不该因为"没注册过"而报错）。
func (r *Registry) Unregister(owner string) error {
	owner = strings.TrimSpace(owner)
	r.mu.Lock()
	defer r.mu.Unlock()
	var errs []error
	for c := range r.byOwner[owner] {
		if err := r.releaseLocked(c); err != nil {
			errs = append(errs, err)
		}
	}
	delete(r.byOwner, owner)
	return errors.Join(errs...)
}

// UnregisterCombo 释放某申请方名下的**某一个**组合键。
//
// 只许释放自己名下那条：别人占着的键释放了就是抢（这里报错，不越权）。
func (r *Registry) UnregisterCombo(owner, combo string) error {
	owner = strings.TrimSpace(owner)
	c, err := Parse(combo)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.byCombo[c]
	if !ok {
		return fmt.Errorf("%w: 组合键 %s 没有注册", ErrNotFound, c)
	}
	if b.Owner != owner {
		return fmt.Errorf("%w: 组合键 %s 属于 %q，不能由 %q 释放", ErrNotFound, c, b.Owner, owner)
	}
	return r.releaseLocked(c)
}

// releaseLocked 从表里摘掉一条记录（调用方持有写锁）。
//
// 平台层注销失败时，本表**仍然释放**（模块已声明不再占用），
// 错误上抛给调用方，由它决定是否提示用户。
func (r *Registry) releaseLocked(c Combo) error {
	b, ok := r.byCombo[c]
	if !ok {
		return nil
	}
	delete(r.byCombo, c)
	if set, ok := r.byOwner[b.Owner]; ok {
		delete(set, c)
		if len(set) == 0 {
			delete(r.byOwner, b.Owner)
		}
	}
	if r.delegate != nil {
		if err := r.delegate.UnregisterHotkey(c); err != nil {
			return fmt.Errorf("热键 %s 真注销失败：%w", c, err)
		}
	}
	return nil
}

// Update 改某条记录的说明文字。
//
// 只许改自己名下那条；组合键本身改不了 —— 要换键请先 UnregisterCombo 再 Register
// （换键不是原地覆盖，否则冲突检测就名存实亡了）。
func (r *Registry) Update(owner, combo, desc string) error {
	owner = strings.TrimSpace(owner)
	c, err := Parse(combo)
	if err != nil {
		return err
	}
	if strings.TrimSpace(desc) == "" {
		return fmt.Errorf("%w: 说明文字不能为空", ErrInvalidCombo)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.byCombo[c]
	if !ok {
		return fmt.Errorf("%w: 组合键 %s 没有注册", ErrNotFound, c)
	}
	if b.Owner != owner {
		return fmt.Errorf("%w: 组合键 %s 属于 %q，不能由 %q 修改", ErrNotFound, c, b.Owner, owner)
	}
	b.Desc = desc
	return nil
}

// Lookup 按组合键查注册记录（写法随意，内部会规范化）。
func (r *Registry) Lookup(combo string) (Binding, bool) {
	c, err := Parse(combo)
	if err != nil {
		return Binding{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, ok := r.byCombo[c]
	if !ok {
		return Binding{}, false
	}
	return *b, true
}

// List 列出当前已注册的全部热键（给设置页与托盘用）。
//
// 排序固定（先申请方、后组合键）⇒ 界面不会每次刷新都换个顺序。
func (r *Registry) List() []Binding {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Binding, 0, len(r.byCombo))
	for _, b := range r.byCombo {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Owner != out[j].Owner {
			return out[i].Owner < out[j].Owner
		}
		return out[i].Combo.String() < out[j].Combo.String()
	})
	return out
}

// ListByOwner 列出某申请方名下的全部热键。
func (r *Registry) ListByOwner(owner string) []Binding {
	owner = strings.TrimSpace(owner)
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Binding, 0, len(r.byOwner[owner]))
	for c := range r.byOwner[owner] {
		if b, ok := r.byCombo[c]; ok {
			out = append(out, *b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Combo.String() < out[j].Combo.String()
	})
	return out
}

// IsTaken 报告该组合键是否已被占用。
func (r *Registry) IsTaken(combo string) bool {
	_, ok := r.Lookup(combo)
	return ok
}

// OwnerOf 报告该组合键被谁占着。
func (r *Registry) OwnerOf(combo string) (string, bool) {
	b, ok := r.Lookup(combo)
	if !ok {
		return "", false
	}
	return b.Owner, true
}

// Count 是当前已注册的条数。
func (r *Registry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.byCombo)
}
