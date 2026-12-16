//go:build windows

package taskbartb

import (
	"bytes"
	"errors"
	"fmt"
	"os"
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
// 否则释放（Extract 幂等）、备好配置文件再起。失败不冒充成功，错误原样上抛。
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
	if err := RecordPlacement(m.Root); err != nil {
		return Status{Note: "落位记账失败：" + err.Error()}, err
	}
	if err := m.ensureINI(); err != nil {
		return Status{Note: "配置文件备置失败：" + err.Error()}, err
	}
	pid, err := m.startFn(exePath)
	if err != nil {
		return Status{Note: "启动失败：" + err.Error()}, err
	}
	return Status{Running: true, PID: pid, Instances: 1, Note: "已启动"}, nil
}

// ensureINI 在起进程前备好配置：释放目录里已有 TaskbarTB.ini 就一个字节不动
// （机主手改的、软件自写的都原样交给 TaskbarTB 自己读）；只有压根没有文件时
// 才落一份出厂默认（与软件自产文件同形，见 config_windows.go）。
func (m *Manager) ensureINI() error {
	_, err := os.Stat(IniPath(m.Root))
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("taskbartb: 查配置文件失败：%w", err)
	}
	return m.WriteConfig(DefaultConfig())
}

// ReadConfig 读盘上生效中的配置：文件不存在回落 DefaultConfig（不算错——
// 没配置就是出厂默认）；文件在但读不了/解不出如实报错，不拿默认值冒充盘上事实。
func (m *Manager) ReadConfig() (Config, error) {
	data, err := os.ReadFile(IniPath(m.Root))
	if errors.Is(err, os.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("taskbartb: 读配置文件失败：%w", err)
	}
	d, err := parseINI(data)
	if err != nil {
		return Config{}, fmt.Errorf("taskbartb: 配置文件读不出文本（%s）：%w", IniPath(m.Root), err)
	}
	return d.config(), nil
}

// WriteConfig 把配置写回释放目录的 TaskbarTB.ini：先读现有文件保序透传
// 未知键与注释（没有文件就用出厂模板），逐键原位重写后原子落位（临时文件 +
// rename）。幂等：产物与盘上一字不差就不重写（mtime 不动）。校验不过直接
// 拒写，绝不产出半截配置。
func (m *Manager) WriteConfig(c Config) error {
	c = c.normalize()
	if err := Validate(c); err != nil {
		return err
	}
	// 落位树里的目录必须"有锚点、账里有名"才合契约（own-layout /
	// own-ledger-truth）。写 INI 会建目录，所以先把 exe 落位并记账——
	// 不然机主只改设置没启动过，versions/ 下就多出一个空壳目录（判据红）。
	if _, err := Extract(m.Root); err != nil {
		return err
	}
	if err := RecordPlacement(m.Root); err != nil {
		return err
	}
	path := IniPath(m.Root)
	data, readErr := os.ReadFile(path)
	var d *iniDoc
	switch {
	case readErr == nil:
		parsed, err := parseINI(data)
		if err != nil {
			return fmt.Errorf("taskbartb: 现有配置文件读不出文本，拒写回免糟蹋（%s）：%w", path, err)
		}
		d = parsed
	case errors.Is(readErr, os.ErrNotExist):
		d = templateDoc()
	default:
		return fmt.Errorf("taskbartb: 读配置文件失败：%w", readErr)
	}
	d.setConfig(c)
	out := d.bytes()
	if readErr == nil && bytes.Equal(data, out) {
		return nil // 幂等：盘上已是这份，不重写
	}
	if err := os.MkdirAll(Dir(m.Root), 0o700); err != nil {
		return fmt.Errorf("taskbartb: 建配置目录失败：%w", err)
	}
	tmp, err := os.CreateTemp(Dir(m.Root), IniFileName+"-*.writing")
	if err != nil {
		return fmt.Errorf("taskbartb: 建临时文件失败：%w", err)
	}
	defer os.Remove(tmp.Name()) // 成功 rename 后此处是 no-op
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return fmt.Errorf("taskbartb: 写配置文件失败：%w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("taskbartb: 关闭临时文件失败：%w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("taskbartb: 配置文件落位失败：%w", err)
	}
	return nil
}

// ApplyConfig 是页面「应用并重启」的后端口径：写 INI → 没在跑就如实说
// "下次启动生效"；在跑则停干净再启，任一环节失败都带着已完成的部分上抛，
// 绝不合并成一句"应用成功"。
func (m *Manager) ApplyConfig(c Config) (Status, error) {
	if err := m.WriteConfig(c); err != nil {
		return m.Status(), err
	}
	if st := m.Status(); !st.Running {
		st.Note = "配置已写入；当前未在运行，下次启动生效"
		return st, nil
	}
	st, err := m.Stop()
	if err != nil {
		return st, errors.Join(errors.New("taskbartb: 配置已写入，但旧实例没停干净，未重启"), err)
	}
	st, err = m.Start()
	if err != nil {
		return st, errors.Join(errors.New("taskbartb: 配置已写入并停了旧实例，但重新启动失败"), err)
	}
	st.Note = "配置已写入，已重启生效"
	return st, nil
}

// Restart 把盘上 INI 应用到运行实例：没在跑就 no-op（下次启动自然生效），
// 在跑则停干净再起。页面的自动写盘只负责落文件，看得见的重启由机主点
// 「重启生效」触发——静默重启会让任务栏反复闪。
func (m *Manager) Restart() (Status, error) {
	if st := m.Status(); !st.Running {
		st.Note = "未在运行，无需重启；下次启动自然用新配置"
		return st, nil
	}
	if st, err := m.Stop(); err != nil {
		return st, err
	}
	st, err := m.Start()
	if err != nil {
		return st, errors.Join(errors.New("taskbartb: 旧实例已停，但重新启动失败"), err)
	}
	st.Note = "已重启生效"
	return st, nil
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
