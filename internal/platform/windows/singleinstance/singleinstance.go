//go:build windows

// Package singleinstance 是**单实例锁**：归墟平台层的一个零件。
//
// 命名（docs/地基决策.md §3 定死，**不许改**）：Global\guixu-single
//
// **为什么不用互斥体的"所有权"（WaitForSingleObject）做锁**：
// 互斥体的所有权属于**线程**，而 Go 的 goroutine 会换线程 ——
// 创建者线程一退出，互斥体就变成 abandoned，另一个实例立刻能抢进来，
// 而第一个进程还活得好好的。所以本包改用"**句柄还在 = 锁着**"的语义：
// 命名互斥体只当"这扇门已经有人推开了"的标记，句柄由本进程一直攥着。
//
// 三重保险（每一重都能单独挡住第二个实例）：
//
//  1. 命名互斥体 Global\<name> —— 快，跨进程都认。
//  2. 跨进程文件锁 —— 互斥体看不见"不同权限上下文"的对方，文件锁看得见。
//  3. 占者记录（谁占着）—— 让"已经有实例在跑"这件事**说得清是谁**，
//     而不是一句"已存在另一个实例"让人自己去猜。
//
// 对外只暴露意图：拿不到锁时给的是 **HeldError**，
// 上层能问出来"被谁占着"，但**看不见任何 Win32 类型**。
package singleinstance

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/filelock"
	"guixu/internal/platform/windows/procinfo"
)

const (
	// Name 是归墟的单实例锁名（**不含**命名空间前缀）。
	//
	// 归一后是 `Global\guixu-single` —— docs/地基决策.md §3 定死，**不许改**，
	// 也不许与 旧实现/ 旧实现的锁名同族（他们用 `Global\BCU-singleinstance`）。
	Name = "guixu-single"

	// globalPrefix 是内核对象的全局命名空间前缀。
	globalPrefix = `Global\`
)

var (
	// ErrHeldBySelf：锁被**本进程**占着（自己又拿了一次）。
	ErrHeldBySelf = errors.New("单实例锁已被本进程占着")
	// ErrHeldByOther：锁被**别的进程**占着。
	ErrHeldByOther = errors.New("单实例锁已被别的进程占着")
)

// Holder 是"占着锁的进程"的信息。
type Holder struct {
	// PID 占锁进程号；查不到时为 0。
	PID int
	// Name 占锁进程的可执行文件名。
	Name string
	// Path 占锁进程的可执行文件路径。
	Path string
	// StartedAt 占锁进程的启动时间。
	StartedAt time.Time
	// Known 为真 = **确认有个活着的进程占着**。
	// 为假 = 占者记录在、但那个进程已经没了（陈旧记录），
	// 或者压根没有记录（占锁的不是归墟自己）。
	Known bool
}

// HeldError 是"锁没拿到，因为有人占着"。
//
// 用 errors.Is 判归属：ErrHeldBySelf（本进程）还是 ErrHeldByOther（别的进程）。
type HeldError struct {
	// LockName 是归一后的锁名（如 `Global\guixu-single`）。
	LockName string
	// Holder 是占锁者信息（Known=false 表示查不到是谁）。
	Holder Holder
	// BySelf 为真表示占锁者就是本进程。
	BySelf bool
}

func (e *HeldError) Error() string {
	if e.BySelf {
		return fmt.Sprintf("单实例锁 %s 已被本进程占着（PID %d）", e.LockName, os.Getpid())
	}
	if e.Holder.Known {
		return fmt.Sprintf("单实例锁 %s 已被别的进程占着：PID %d（%s，%s）",
			e.LockName, e.Holder.PID, e.Holder.Name, e.Holder.Path)
	}
	return fmt.Sprintf("单实例锁 %s 已被别的进程占着（占的是谁查不到）", e.LockName)
}

// Unwrap 让 errors.Is 能分出"本进程"还是"别的进程"。
func (e *HeldError) Unwrap() error {
	if e.BySelf {
		return ErrHeldBySelf
	}
	return ErrHeldByOther
}

// Lock 是一次**成功**的单实例持锁。
//
// 零值不可用：必须由 Acquire / AcquireIn 造出来。
type Lock struct {
	name   string // 内核对象名（`Global\xxx`）
	base   string // 文件基名（锁文件与占者记录都用它）
	dir    string
	handle windows.Handle
	file   *filelock.Lock
	pid    int
}

// Name 返回归一后的锁名（如 `Global\guixu-single`）。
func (l *Lock) Name() string {
	if l == nil {
		return ""
	}
	return l.name
}

// Acquire 抢单实例锁（用默认运行时目录）。
func Acquire(name string) (*Lock, error) {
	return AcquireIn(RuntimeDir(), name)
}

// AcquireIn 在指定目录抢单实例锁。
//
// 目录里会放两样东西：
//
//	<base>.lock   —— 第二重保险的跨进程文件锁
//	<base>.owner  —— 占者记录（谁占着）
//
// 拿不到锁时返回 **HeldError**（errors.As 取得到），错误信息里带占者。
func AcquireIn(dir, name string) (*Lock, error) {
	full := qualify(name)
	if full == "" {
		return nil, errors.New("锁名不能为空")
	}
	if dir == "" {
		return nil, errors.New("锁目录不能为空")
	}

	// ① 本进程是不是已经拿着这把锁？是的话直接说清楚（自占 = 逻辑错，不是"别人"）。
	if _, ok := heldLock(full); ok {
		return nil, &HeldError{LockName: full, BySelf: true, Holder: selfHolder()}
	}

	// ② 第一重保险：命名互斥体。
	namePtr, err := windows.UTF16PtrFromString(full)
	if err != nil {
		return nil, fmt.Errorf("锁名不合法（%s）：%w", full, err)
	}
	handle, err := windows.CreateMutex(nil, false, namePtr)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			// 抢不到：句柄指向的是别人已经建好的对象，必须立刻还回去。
			windows.CloseHandle(handle)
			return nil, heldError(full, dir, name)
		}
		return nil, fmt.Errorf("创建单实例锁失败（%s）：%w", full, err)
	}

	base := sanitize(name)

	// ③ 第二重保险：跨进程文件锁。
	fl, err := filelock.Acquire(filepath.Join(dir, base+".lock"))
	if err != nil {
		windows.CloseHandle(handle)
		if errors.Is(err, filelock.ErrHeld) {
			return nil, heldError(full, dir, name)
		}
		return nil, fmt.Errorf("加第二重保险（文件锁）失败：%w", err)
	}

	// ④ 占者记录：让下一个实例说得出"被谁占着"。
	rec := ownerRecord{PID: os.Getpid()}
	if p, perr := procinfo.Query(uint32(os.Getpid())); perr == nil {
		rec.Exe = p.Path
		rec.StartedAt = p.StartedAt.UnixNano()
	}
	if err := writeOwner(dir, base, rec); err != nil {
		// 记不下来不算致命：锁已经拿到了，只是"被谁占着"这件事说不清。
		// 但**不许吞掉**：往标准错误说一句，判据能看见。
		fmt.Fprintf(os.Stderr, "归墟：写占者记录失败（%v）—— 锁仍已拿到，但下一个实例会说不清是谁占着\n", err)
	}

	l := &Lock{name: full, base: base, dir: dir, handle: handle, file: fl, pid: rec.PID}
	registerHeld(full, l)
	return l, nil
}

// AcquireWait 抢锁，抢不到就**等**（≤timeout）：自更新重启的交接用。
//
// 时序：旧进程 Relaunch 新实例后立刻退出，而新实例启动到抢锁只有毫秒级间隙——
// 独占式 Acquire 会在这里把"旧进程还没咽气"误读成"另一份在跑"，新实例退出，
// 两头都没窗口。等待轮询把这几百毫秒让出来；超时后如实返回占者信息。
// 非"被占"错误（锁名非法等）与**本进程自占**（逻辑错，等多久都一样）不等待，立即报。
func AcquireWait(name string, timeout time.Duration) (*Lock, error) {
	return AcquireInWait(RuntimeDir(), name, timeout)
}

// AcquireInWait 是 AcquireIn 的等待版（目录可注入，测试不打真互斥体也能跑交接）。
func AcquireInWait(dir, name string, timeout time.Duration) (*Lock, error) {
	const poll = 100 * time.Millisecond
	deadline := time.Now().Add(timeout)
	for {
		lock, err := AcquireIn(dir, name)
		if err == nil {
			return lock, nil
		}
		var held *HeldError
		if !errors.As(err, &held) || held.BySelf {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, err
		}
		time.Sleep(poll)
	}
}

// Release 放锁。**可重复调用**（第二次起返回 nil）。
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	unregisterHeld(l.name)

	var errs []error
	// 只删自己的占者记录 —— 要是已经被别人接手了，就不许删他的那份。
	if rec, ok := readOwnerRecord(l.dir, l.base); ok && rec.PID == l.pid {
		if err := os.Remove(filepath.Join(l.dir, l.base+".owner")); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, fmt.Errorf("清理占者记录失败：%w", err))
		}
	}
	if l.file != nil {
		if err := l.file.Release(); err != nil {
			errs = append(errs, err)
		}
		l.file = nil
	}
	if l.handle != 0 {
		if err := windows.CloseHandle(l.handle); err != nil {
			errs = append(errs, fmt.Errorf("关闭单实例锁失败：%w", err))
		}
		l.handle = 0
	}
	return errors.Join(errs...)
}

// RuntimeDir 返回单实例锁的运行时目录（数据根下的 runtime 子目录）。
//
// 数据根口径的**唯一实现**在 internal/dataroot —— 本包原先自带一份
// （便携优先：同盘有 guixu\ 就用它，否则 %APPDATA%\guixu\），
// 并在注释里写明「等有第二个消费者就挪成独立的 dataroot 包，
// 不许两份口径各写一遍」。接管位落地就是那个第二个消费者，
// 所以这里改成调用，本包不再自己算。
func RuntimeDir() string { return dataroot.RuntimeDir() }

// qualify 把逻辑锁名归一成内核对象名。
//
// 没写命名空间的按全局命名空间补上 —— 单实例要跨登录会话生效。
func qualify(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if strings.Contains(name, `\`) {
		return name
	}
	return globalPrefix + name
}

// sanitize 把锁名变成能当文件名的基名。
func sanitize(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

// ownerRecord 是占者记录（落盘）。
type ownerRecord struct {
	PID       int    `json:"pid"`
	Exe       string `json:"exe,omitempty"`
	StartedAt int64  `json:"startedAtUnixNano,omitempty"`
}

func ownerPath(dir, base string) string {
	return filepath.Join(dir, base+".owner")
}

// writeOwner 原子写占者记录（先写临时文件再改名 ⇒ 读的人不会读到半截 JSON）。
func writeOwner(dir, base string, rec ownerRecord) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("序列化占者记录失败：%w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("准备运行时目录失败（%s）：%w", dir, err)
	}
	tmp := ownerPath(dir, base) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return fmt.Errorf("写占者记录失败：%w", err)
	}
	if err := os.Rename(tmp, ownerPath(dir, base)); err != nil {
		return fmt.Errorf("落占者记录失败：%w", err)
	}
	return nil
}

// readOwnerRecord 读占者记录。
func readOwnerRecord(dir, base string) (ownerRecord, bool) {
	data, err := os.ReadFile(ownerPath(dir, base))
	if err != nil {
		return ownerRecord{}, false
	}
	var rec ownerRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return ownerRecord{}, false
	}
	if rec.PID <= 0 {
		return ownerRecord{}, false
	}
	return rec, true
}

// readHolder 读占者并**用进程表复核**。
//
// 复核两件事：进程还在不在、启动时间对不对（PID 会被复用）。
// 复核不过 ⇒ 这条记录是陈的 ⇒ Holder.Known=false。
func readHolder(dir, base string) Holder {
	rec, ok := readOwnerRecord(dir, base)
	if !ok {
		return Holder{}
	}
	h := Holder{PID: rec.PID}
	p, err := procinfo.Query(uint32(rec.PID))
	if err != nil {
		return h
	}
	if rec.StartedAt != 0 && !p.StartedAt.IsZero() && p.StartedAt.UnixNano() != rec.StartedAt {
		return h
	}
	h.Name = p.Name
	h.Path = p.Path
	h.StartedAt = p.StartedAt
	h.Known = true
	return h
}

// heldError 造一个"锁被占着"的错误。
func heldError(full, dir, name string) *HeldError {
	h := readHolder(dir, sanitize(name))
	return &HeldError{
		LockName: full,
		Holder:   h,
		BySelf:   h.Known && h.PID == os.Getpid(),
	}
}

// selfHolder 描述本进程自己。
func selfHolder() Holder {
	h := Holder{PID: os.Getpid(), Known: true}
	if p, err := procinfo.Query(uint32(os.Getpid())); err == nil {
		h.Name = p.Name
		h.Path = p.Path
		h.StartedAt = p.StartedAt
	}
	return h
}

// 进程内登记表：同一进程里谁攥着哪把锁。
var (
	heldMu sync.Mutex
	held   = map[string]*Lock{}
)

func heldLock(name string) (*Lock, bool) {
	heldMu.Lock()
	defer heldMu.Unlock()
	l, ok := held[name]
	return l, ok
}

func registerHeld(name string, l *Lock) {
	heldMu.Lock()
	defer heldMu.Unlock()
	held[name] = l
}

func unregisterHeld(name string) {
	heldMu.Lock()
	defer heldMu.Unlock()
	delete(held, name)
}
