//go:build windows

package taskbartb

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/procinfo"
)

// stopWait 是单次停止动作的等待上限（优雅一段、强杀一段）。
const stopWait = 3 * time.Second

// Status 是 TaskbarTB 的如实运行快照。
type Status struct {
	// Running 是否有从释放路径跑起来的实例（不含用户从别处双开的副本）。
	Running bool
	// PID 首个实例的进程号；0 = 未在跑。
	PID uint32
	// Instances 同时运行的实例数（正常应为 1）。
	Instances int
	// Note 是启停动作或异常的人话结果（不粉饰：失败、已在跑、强杀都原样说）。
	Note string
}

// Manager 管"归墟释放的那一份"的生命周期。
//
// 三个函数字段是生命周期测试的注入口：**测试绝不真起 TaskbarTB 改机主任务栏**
// （红线），桩只动内存；默认实现才碰 procexec/procinfo。
type Manager struct {
	// Root 是归墟数据根（dataroot.Root() 口径，本包不 import dataroot）。
	Root string

	// startFn 起进程并返回 PID；失败返回的进程号无意义。
	startFn func(exePath string) (uint32, error)
	// stopFn 结束一个 PID，返回 procexec 的结果口径（优雅/强杀/仍在跑）。
	stopFn func(pid uint32) (procexec.Result, error)
	// findFn 按镜像完整路径找全部实例。
	findFn func(exePath string) ([]uint32, error)
}

// New 造一个接好真实平台实现的 Manager。
func New(root string) *Manager {
	m := &Manager{Root: root}
	m.startFn = func(exePath string) (uint32, error) {
		h, err := procexec.Start(exePath, procexec.Options{WorkDir: filepath.Dir(exePath)})
		if err != nil {
			return 0, err
		}
		return h.PID, nil
	}
	m.stopFn = stopProcess
	m.findFn = findByPath
	return m
}

// Status 现问现答：按释放路径扫进程表，不缓存、不猜。
// 枚举失败不当"没在跑"——Running=false 但 Note 里明说查不了。
func (m *Manager) Status() Status {
	pids, err := m.findFn(ExePath(m.Root))
	switch {
	case err != nil:
		return Status{Note: "无法枚举进程：" + err.Error()}
	case len(pids) == 0:
		return Status{}
	}
	st := Status{Running: true, PID: pids[0], Instances: len(pids)}
	if len(pids) > 1 {
		st.Note = fmt.Sprintf("同时有 %d 个实例在跑", len(pids))
	}
	return st
}

// Start 先探已在跑的实例（跑了就不重复起，如实报"已在运行"），
// 否则释放（Extract 幂等）再起。失败不冒充成功，错误原样上抛。
func (m *Manager) Start() (Status, error) {
	st := m.Status()
	switch {
	case st.Running:
		st.Note = "已在运行，未重复启动"
		return st, nil
	case st.Note != "":
		return st, errors.New("taskbartb: " + st.Note) // 枚举坏了就停手，不带病起进程
	}
	exePath, err := Extract(m.Root)
	if err != nil {
		return Status{Note: "释放失败：" + err.Error()}, err
	}
	pid, err := m.startFn(exePath)
	if err != nil {
		return Status{Note: "启动失败：" + err.Error()}, err
	}
	return Status{Running: true, PID: pid, Instances: 1, Note: "已启动"}, nil
}

// Stop 结束该路径起的全部实例，收尾再按 find 复核一次：
// 本来没跑就说"本来就未在运行"；复核仍在跑就返回错误，不粉饰成停成功。
func (m *Manager) Stop() (Status, error) {
	pids, err := m.findFn(ExePath(m.Root))
	if err != nil {
		st := Status{Note: "无法枚举进程：" + err.Error()}
		return st, errors.New("taskbartb: " + st.Note)
	}
	if len(pids) == 0 {
		return Status{Note: "本来就未在运行，未做任何操作"}, nil
	}
	var results []string
	var errs []error
	for _, pid := range pids {
		r, err := m.stopFn(pid)
		if err != nil {
			errs = append(errs, fmt.Errorf("PID %d: %w", pid, err))
			results = append(results, fmt.Sprintf("PID %d: 停止出错（%v）", pid, err))
			continue
		}
		results = append(results, fmt.Sprintf("PID %d: %s", pid, r))
	}
	st := m.Status()
	st.Note = strings.Join(results, "；")
	if st.Running {
		return st, errors.New("taskbartb: 尽力后仍有实例未结束（" + st.Note + "）")
	}
	if len(errs) != 0 {
		// 进程没了但过程报过错：结果以复核为准，错误仍如实带回。
		return st, errors.Join(errs...)
	}
	return st, nil
}

// stopProcess 先优雅（托盘程序可能压根没有可关的顶层窗），
// NoWindowToAsk / StillAlive 升级强杀；结果口径由 procexec 如实给。
func stopProcess(pid uint32) (procexec.Result, error) {
	r, err := procexec.Stop(pid, false, stopWait)
	if err != nil || r == procexec.ClosedGracefully || r == procexec.Killed {
		return r, err
	}
	return procexec.Stop(pid, true, stopWait)
}

// findByPath 按镜像完整路径列实例 PID（procinfo 已做大小写不敏感的规范化比对）。
func findByPath(exePath string) ([]uint32, error) {
	procs, err := procinfo.FindByPath(exePath)
	if err != nil {
		return nil, err
	}
	pids := make([]uint32, 0, len(procs))
	for _, p := range procs {
		pids = append(pids, p.PID)
	}
	return pids, nil
}
