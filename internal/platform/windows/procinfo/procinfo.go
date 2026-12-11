//go:build windows

// Package procinfo 是**进程查询**：归墟平台层的一个零件。
//
// 为什么需要它：归墟要回答"这家软件装了没、它现在跑没跑"。
// 答案不能靠"注册表里有就算装了"（账实不符，红线 B5），
// 也不许靠"扫窗口标题"（会漏掉托盘常驻、且容易误判），
// 只能落到**进程**这一层。
//
// 口径（红线 A2 的同一条纪律）：**查不到必须报错，不许折成零值** ——
// "这个进程不存在"和"这个进程存在但我没权限看"是两回事：
// 前者是事实，后者是盲区。本包把两者分开：前者 ErrNotFound，后者 ErrAccessDenied。
//
// 已知边界：
//   - 枚举用 Toolhelp 快照，快照是**某一刻**的，不是原子的；
//     拿到底之后进程可能已经退出 —— 所以 Query 的结果永远是"那一刻的"。
//   - 系统保护进程（PID 4 等）拿不到路径与启动时间，属预期内的盲区，
//     会以 ErrAccessDenied 上报，而不是悄悄给零值。
package procinfo

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	// ErrNotFound 表示**这个进程不存在**（或已退出）。
	ErrNotFound = errors.New("进程不存在")
	// ErrAccessDenied 表示进程存在，但当前权限**看不透**它（多半是系统进程）。
	ErrAccessDenied = errors.New("进程存在但无权读取详情")
)

// Process 是一个进程的可执行信息。
type Process struct {
	// PID 进程号。
	PID uint32
	// Name 可执行文件名（含 .exe），来自系统进程表。
	Name string
	// Path 可执行文件完整路径；取不到时为空。
	Path string
	// StartedAt 启动时间；取不到时为零值。
	StartedAt time.Time
	// DetailErr 记录"名字拿到了但详情取不到"的原因。
	// 不静默丢：上层要能区分"没有这进程"和"这进程存在但看不透"。
	DetailErr error
}

// Query 按 PID 查进程。
//
//   - 进程不存在 → (nil, ErrNotFound)
//   - 进程存在但无权读详情 → (p, ErrAccessDenied)，p 里至少有名字
//   - 正常 → (p, nil)
func Query(pid uint32) (*Process, error) {
	if pid == 0 {
		return nil, fmt.Errorf("%w：PID 0 不是有效进程号（系统空闲进程不算）", ErrNotFound)
	}
	entries, err := snapshot()
	if err != nil {
		return nil, fmt.Errorf("枚举进程失败：%w", err)
	}
	var hit *windows.ProcessEntry32
	for i := range entries {
		if entries[i].ProcessID == pid {
			hit = &entries[i]
			break
		}
	}
	if hit == nil {
		return nil, fmt.Errorf("%w：PID %d", ErrNotFound, pid)
	}

	p := &Process{PID: pid, Name: windows.UTF16ToString(hit.ExeFile[:])}
	if err := fillDetails(p); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			p.DetailErr = err
			return p, fmt.Errorf("%w：PID %d（%s）：%v", ErrAccessDenied, pid, p.Name, err)
		}
		p.DetailErr = err
		return p, fmt.Errorf("取进程详情失败：PID %d（%s）：%w", pid, p.Name, err)
	}
	return p, nil
}

// IsAlive 判活：此刻这个 PID 在不在。
//
// 与 Query 的区别：IsAlive **只问"在不在"**，不追问详情 ⇒
// 系统进程不会被 IsAlive 判成"不在"。
func IsAlive(pid uint32) bool {
	if pid == 0 {
		return false
	}
	entries, err := snapshot()
	if err != nil {
		return false
	}
	for i := range entries {
		if entries[i].ProcessID == pid {
			return true
		}
	}
	return false
}

// Scan 是**一轮查询**用的进程表：抓一次快照，按不同名字/路径反复查。
//
// 为什么要它：一轮探活要问 50+ 家在不在跑。逐家各抓一遍全机进程表 =
// 每轮 50 份快照（每份 ~300 条 × 560 B）+ 每份把全部名字转一遍字符串，
// 实测这就是界面进程九成的分配量来源。
//
// 为什么**不做跨轮缓存**：快照是某一刻的，下一轮必须重抓 ——
// 拿上一轮的快照冒充"现在"违反红线 A2（查不到必须报错，不许拿旧的演）。
// 于是一轮之内共用一份，既省，又让这一轮的判定彼此**说的是同一个时刻**。
type scanEntry struct {
	pid   uint32
	name  string // 系统进程表里的原名（含 .exe）
	lower string // 比较用（已小写）
}

type Scan struct {
	entries []scanEntry
}

// Open 抓一份进程表快照，供本轮反复查。
func Open() (*Scan, error) {
	entries, err := snapshot()
	if err != nil {
		return nil, fmt.Errorf("枚举进程失败：%w", err)
	}
	out := make([]scanEntry, 0, len(entries))
	for i := range entries {
		name := windows.UTF16ToString(entries[i].ExeFile[:])
		out = append(out, scanEntry{pid: entries[i].ProcessID, name: name, lower: strings.ToLower(name)})
	}
	return &Scan{entries: out}, nil
}

// ByName 查名字匹配的实例（带不带 .exe 都行，大小写不敏感）；只对命中的取详情。
func (sc *Scan) ByName(name string) ([]*Process, error) {
	target := strings.ToLower(strings.TrimSpace(name))
	if target == "" {
		return nil, errors.New("进程名不能为空")
	}
	if !strings.HasSuffix(target, ".exe") {
		target += ".exe"
	}
	var out []*Process
	for i := range sc.entries {
		if sc.entries[i].lower != target {
			continue
		}
		p := &Process{PID: sc.entries[i].pid, Name: sc.entries[i].name}
		if err := fillDetails(p); err != nil {
			// 详情取不到（多半是权限），名字仍然可信 —— 记下来，不静默丢
			p.DetailErr = err
		}
		out = append(out, p)
	}
	return out, nil
}

// ByPath 先按文件名粗筛再比完整路径：逐个打开全机进程太贵，名字先挡一道。
func (sc *Scan) ByPath(path string) ([]*Process, error) {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return nil, errors.New("进程路径不能为空")
	}
	byName, err := sc.ByName(filepath.Base(clean))
	if err != nil {
		return nil, err
	}
	var out []*Process
	for _, p := range byName {
		if p.Path == "" {
			continue
		}
		if strings.EqualFold(filepath.Clean(p.Path), clean) {
			out = append(out, p)
		}
	}
	return out, nil
}

// FindByName 按可执行文件名查所有实例（带不带 .exe 都行，大小写不敏感）。
//
// 用于"这家软件跑没跑"—— 常常不止一个实例（多开、helper 进程）。
// 一次问多家请用 Open + Scan.ByName，别每家重抓一遍快照。
func FindByName(name string) ([]*Process, error) {
	sc, err := Open()
	if err != nil {
		return nil, err
	}
	return sc.ByName(name)
}

// FindByPath 按可执行文件完整路径查所有实例。
//
// 一次问多条路径请用 Open + Scan.ByPath。
func FindByPath(path string) ([]*Process, error) {
	sc, err := Open()
	if err != nil {
		return nil, err
	}
	return sc.ByPath(path)
}

// snapshot 抓一份进程表快照。
func snapshot() ([]windows.ProcessEntry32, error) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("抓进程快照失败：%w", err)
	}
	defer windows.CloseHandle(h)

	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	if err := windows.Process32First(h, &e); err != nil {
		return nil, fmt.Errorf("读进程快照首条失败：%w", err)
	}
	var out []windows.ProcessEntry32
	for {
		out = append(out, e)
		if err := windows.Process32Next(h, &e); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return nil, fmt.Errorf("读进程快照失败：%w", err)
		}
	}
	return out, nil
}

// fillDetails 就地补齐 Path 与 StartedAt。
//
// 取不到的部分**记错不折零**：路径读不到就报错，调用方据此把
// StartedAt 为零的结果当成"没取到"而不是"1970 年启动"。
func fillDetails(p *Process) error {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.PID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)

	var errs []error
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		errs = append(errs, fmt.Errorf("读启动时间失败：%w", err))
	} else {
		p.StartedAt = time.Unix(0, creation.Nanoseconds())
	}
	buf := make([]uint16, 4096)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		errs = append(errs, fmt.Errorf("读可执行文件路径失败：%w", err))
	} else {
		p.Path = windows.UTF16ToString(buf[:size])
	}
	return errors.Join(errs...)
}
