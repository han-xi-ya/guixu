package engine

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/msgwin"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/platform/windows/procinfo"
	"guixu/internal/spec"
)

// ProcessControl 是**「启停」位**的意图型接口。
//
// 引擎只定义"要做什么"，具体 Win32 动作由平台层提供能力（方向：engine → platform，
// 平台层不 import 引擎 —— 判据卡着）。本层的实现只做**编排**：读 spec 数据、
// 查归墟自己的落位、决定要不要提权，然后调平台能力。
//
// 三条纪律：
//  1. **收尾中间态**：旧实现留过 `flclash_0.8.98.removing-<ts>` 的残留目录，
//     stop 必须能收尾这种中断现场（红线 B2）。
//  2. **强杀要先确认**：wsl 的"停止"必须弹框指名道姓说清会丢什么（红线 A4）。
//  3. **做不到就明说**：不许留一个点了不会成事的入口（红线 A3）。
type ProcessControl interface {
	// Start 启动某一家软件的某个版本。
	Start(id string, version string) error
	// Stop 停止某一家软件。
	//
	// force 为真表示允许强杀；**强杀前必须由上层确认**（红线 A4），
	// 本接口不替上层做确认，但也不许在 force=false 时偷偷强杀。
	Stop(id string, force bool) error
	// Alive 探活：软件进程还在不在。
	Alive(id string) (bool, error)
}

// WindowWake 是**「唤窗」位**的意图型接口。
//
// # 为什么"唤不回来"要能明说
//
// 旧实现ccswitch 那颗「打开窗口」长期是 `served=Unwired` —— 机主看到的是
// 一颗**点了不会成事的假钮**（红线 A3）。根因是引擎只有"按 PID 找可见窗"
// 一条路，而那家常态是"进程在、窗不可见"。
//
// ⇒ 本接口必须能表达"这一家唤不回来"，不许把失败包装成成功。
type WindowWake interface {
	// Wake 尝试唤回或激活某一家软件的窗口。
	//
	// 返回 ErrWakeUnavailable 表示**这一家在结构上唤不回来**
	// （不是这次没唤到），上层据此把那颗钮**撤掉或禁用**，
	// 而不是留一个点了没反应的入口。
	Wake(id string) error
	// CanWake 静态判定：这一家有没有可用的唤窗通路。
	//
	// 这是给界面用的：画钮之前先问，没有通路就别画。
	CanWake(id string) bool
}

// ErrWakeUnavailable 表示"这一家在结构上唤不回来"。
var ErrWakeUnavailable = fmt.Errorf("该软件没有可用的唤窗通路")

// LocalProcess 是「启停」位的实现：**只管归墟自己落位里的那份**。
//
// # 为什么"起"必须以归墟自己的落位为准
//
// 旧实现在跑时，同名软件可能是**它家目录里的那份**（实测 airsnip 的进程镜像
// 就落在旧数据根里）。归墟要"自己托管"，起进程就只能按自己的落位路径起 ——
// 否则会变成一个"管着别人家文件"的假托管。
// 探活按同样的路径查（procinfo.FindByPath），**不按进程名查**：
// 名字相同而来源不同的两个实例，按名字查会把别人家的算成自己托管的。
//
// # 强杀不是引擎能替机主做的决定（红线 A4）
//
// `Stop(force=false)` 只走优雅路径；关不掉时如实返回错误并说明"要停需要确认强杀"，
// **绝不偷偷 TerminateProcess**。force=true 表示上层已经问过机主。
type LocalProcess struct {
	// OwnRoot 是归墟数据根（空 = dataroot.Root()）。
	OwnRoot string
	// GraceWait 是优雅关闭愿意等的时长（默认 5 秒）。
	GraceWait time.Duration
}

// Root 返回解析后的数据根（空字段 → dataroot.Root()）。
//
// 为什么必须导出：调用方（命令行）要拿同一枚根去读账。本包的字段 OwnRoot
// 允许留空表示"用默认"，但**默认值的解析只在这里做一次** ——
// 外面各自判一次空，就会出现"一个命令说已托管、另一个说未托管"的自相矛盾
// （实测撞到过：status 读空根拿不到账，update 走 DefaultHost 却读到了）。
func (p LocalProcess) Root() string { return p.root() }

func (p LocalProcess) root() string {
	if p.OwnRoot != "" {
		return p.OwnRoot
	}
	return dataroot.Root()
}

func (p LocalProcess) wait() time.Duration {
	if p.GraceWait > 0 {
		return p.GraceWait
	}
	return 5 * time.Second
}

// specOf 取出这一家的数据声明（没有 spec 就没法知道 exe 叫什么）。
func specOf(id string) (spec.Spec, error) {
	s, ok := spec.Get(id)
	if !ok {
		return spec.Spec{}, fmt.Errorf("%s 没有登记 spec，不知道它的可执行文件叫什么", id)
	}
	if s.Process.Exe == "" {
		return spec.Spec{}, fmt.Errorf("spec %q 没填可执行文件名，启停位无从下手", id)
	}
	return s, nil
}

// ActiveVersion 返回归墟认定的生效版本；没认定就报出来并列出可起版本。
//
// 为什么不许自动挑一个：**"生效版本"是机主的决定**（airsnip 两家版本不同这条
// 就还悬着）。程序替机主选一个并开始跑，等于用既成事实代替裁定。
func (p LocalProcess) ActiveVersion(id string) (string, error) {
	led, err := ledger.ReadOwnLedger(p.root())
	if err != nil {
		return "", err
	}
	e, ok := led.Entries[id]
	if !ok || e.ActiveVersion == "" {
		var have []string
		if ok {
			have = e.Versions
		}
		return "", fmt.Errorf("%s 还没有认定生效版本（已落位：%s）—— 起之前请先指定版本，或认定生效版本",
			id, strings.Join(have, ", "))
	}
	return e.ActiveVersion, nil
}

// exePath 解析某家某版在自己落位里的可执行文件。
func (p LocalProcess) exePath(s spec.Spec, version string) (string, error) {
	book, err := ledger.ReadOwnLedger(p.root())
	if err != nil {
		return "", err
	}
	dir, err := LocalVersionDir(p.root(), book, s.ID, NormalizeVersion(version))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, s.Process.Exe), nil
}

// Start 起某家某版（version 传空 = 用认定的生效版本）。
func (p LocalProcess) Start(id string, version string) error {
	s, err := specOf(id)
	if err != nil {
		return err
	}
	if s.Process.Headless {
		return fmt.Errorf("%s 是无驻留形态（命令行/智能体按需调用），没有\"启动\"这回事——归墟只管它的版本与落位", s.NameCN)
	}
	v := strings.TrimSpace(version)
	if v == "" {
		v, err = p.ActiveVersion(id)
		if err != nil {
			return err
		}
	}
	exe, err := p.exePath(s, v)
	if err != nil {
		return err
	}
	// 已在跑就别再起第二份：多数托管软件自带全局单实例（第二份会交接后自灭），
	// 但**那不是归墟能保证的**（spec 的 SingleInstanceGlobal 是实证而非约束）。
	if running := p.runningPIDs(s, v); len(running) > 0 {
		return fmt.Errorf("%s %s 已经在跑（pid %s）—— 要重启请先停止",
			id, v, joinPIDs(running))
	}
	if s.Quirks.SharedProfile != "" {
		return ledger.WithOwnWrite(p.root(), func(b *ledger.OwnLedger) error {
			dir, err := LocalVersionDir(p.root(), b, id, v)
			if err != nil {
				return err
			}
			if err := prepareSharedProfile(p.root(), b, s, dir); err != nil {
				return err
			}
			return p.launchVersion(s, filepath.Join(dir, s.Process.Exe))
		})
	}
	return p.launchVersion(s, exe)
}

func (p LocalProcess) launchVersion(s spec.Spec, exe string) error {
	if s.Quirks.SharedProfile != "" && s.MCP != nil && s.MCP.UnsetProfileEnv != "" {
		cmd := exec.Command(exe, s.Process.Args...)
		cmd.Dir = filepath.Dir(exe)
		cmd.Env = append(cmd.Environ(), s.MCP.UnsetProfileEnv+"=")
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	if s.Process.SessionOwned {
		return fmt.Errorf("%s 需要由专属控制台或前台 CLI 启动", s.NameCN)
	}
	if s.Quirks.PortableProfileDir {
		cmd, err := portableProfileCommand(p.root(), s.ID, exe, s.Process.Args)
		if err != nil {
			return err
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	h, err := procexec.Start(exe, procexec.Options{
		WorkDir: filepath.Dir(exe),
		Args:    s.Process.Args,
		Elevate: s.Quirks.Elevate, // 数据说话：上游清单要求管理员的，必须走 runas
	})
	if err != nil {
		if errors.Is(err, procexec.ErrElevationDeclined) {
			return fmt.Errorf("%s 需要管理员运行，而 UAC 那一步被点了『否』：%w", s.ID, err)
		}
		return err
	}
	if h.PID == 0 {
		// 起是起来了，但归墟拿不到它的 pid ⇒ 探活与停止都管不到它。
		// 如实报，不许演成"托管成功"（红线 A2）。
		return fmt.Errorf("%s 已启动但归墟拿不到它的进程号（提权路径的已知限制）—— "+
			"这一份归墟管不了，请改用非提权方式起或手工接管", s.ID)
	}
	return nil
}

// runningPIDs 按**自己落位的路径**查在跑的进程 pid。
func (p LocalProcess) runningPIDs(s spec.Spec, version string) []uint32 {
	exe, err := p.exePath(s, version)
	if err != nil {
		return nil
	}
	ps, err := procinfo.FindByPath(exe)
	if err != nil {
		return nil
	}
	var out []uint32
	for _, x := range ps {
		out = append(out, x.PID)
	}
	return out
}

// Alive 探活：归墟自己落位的那份在不在跑。
//
// 外部起的同名实例**不算**（那是别人家的文件）—— 但这一家若声明了
// `Quirks.ExternalInstances`，动作投递仍然可以打到它身上（见 engine.RunAction），
// 两件事分开说，不许混成"软件在跑"。
func (p LocalProcess) Alive(id string) (bool, error) {
	s, err := specOf(id)
	if err != nil {
		return false, err
	}
	v, err := p.ActiveVersion(id)
	if err != nil {
		return false, err
	}
	return len(p.runningPIDs(s, v)) > 0, nil
}

// Stop 停止某家。force=false 只走优雅路径。
func (p LocalProcess) Stop(id string, force bool) error {
	state, err := p.Presence(id)
	if err != nil {
		return err
	}
	stopped := false
	for _, instance := range state.Instances {
		if !instance.Current {
			continue
		}
		if err := p.ControlCurrent(id, state.Active, &instance, force); err != nil {
			return err
		}
		stopped = true
	}
	if !stopped {
		return fmt.Errorf("%s 的归墟生效版本没有在跑", id)
	}
	return nil
}

func joinPIDs(in []uint32) string {
	out := make([]string, 0, len(in))
	for _, x := range in {
		out = append(out, fmt.Sprint(x))
	}
	return strings.Join(out, ",")
}

// DataWake 是「唤窗」位的实现：**能不能唤由 spec 声明决定，不靠猜**。
//
// 实测教训（旧实现ccswitch 那颗 `served=Unprovable` 的假钮）：引擎只有
// "按 pid 找可见窗"一条路时，对"常驻无主窗"的软件必然失败，
// 而界面还会把那颗钮画着让人点。⇒ 本实现**先看声明再动手**：
// spec 没声明可见窗判据（WindowTitleLike）的家，直接说唤不回来，界面就不画那颗钮。
// 声明了的，去找该进程**可见且有标题**的顶层窗置前（msgwin.FindByPID 的口径）。
type DataWake struct{}

func (DataWake) CanWake(id string) bool {
	s, ok := spec.Get(id)
	if !ok {
		return false
	}
	return strings.TrimSpace(s.Process.WindowTitleLike) != ""
}

func (DataWake) Wake(id string) error {
	s, ok := spec.Get(id)
	if !ok {
		return fmt.Errorf("%w：%s 没有登记 spec", ErrWakeUnavailable, id)
	}
	if strings.TrimSpace(s.Process.WindowTitleLike) == "" {
		return fmt.Errorf("%w：%s 的 spec 没声明可见窗判据（这类软件靠命令通道控制，不靠唤窗）",
			ErrWakeUnavailable, id)
	}
	pids := LocalProcess{}.runningPIDs(s, mustActive(id))
	if len(pids) == 0 {
		return fmt.Errorf("%s 没有在跑（按归墟自己的落位查的）—— 没有窗可唤", id)
	}
	for _, pid := range pids {
		hwnd := msgwin.FindByPID(pid)
		if hwnd == 0 {
			continue
		}
		if !msgwin.Focus(hwnd) {
			return fmt.Errorf("找到了 %s 的窗口但置前失败（可能在别的桌面或被前台锁挡住）", id)
		}
		return nil
	}
	return fmt.Errorf("%s 声明有可见窗，但按落位找到的进程里没有可置前的窗（标题判据 %q 也没帮上忙）",
		id, s.Process.WindowTitleLike)
}

// mustActive 取生效版本，取不到就返回空串（Wake 会因此报"没在跑"，不是 panic）。
func mustActive(id string) string {
	v, err := LocalProcess{}.ActiveVersion(id)
	if err != nil {
		return ""
	}
	return v
}

// Instance 是一处正在跑的实例。
type Instance struct {
	PID     uint32
	ExePath string
	// Ours 表示这份就在归墟自己的落位里（其余算"别处的实例"）。
	Ours bool
	// PathKnown 为假表示系统没给出可执行路径（权限不足时的常态）。
	//
	// 为什么要单独标出来：路径拿不到就**无从判断这是不是归墟那份**，
	// 悄悄算成"别处的"是在编事实（红线 A2）。
	PathKnown bool
}

// Instances 列出这一家**所有**在跑的实例，并分出"归墟自己那份"与"别处的"。
//
// 为什么两个都要报：实测 airsnip 的单实例锁是**全局**的（spec 的
// SingleInstanceGlobal 位），归墟起的副本会在约 500ms 内把活交给
// 已在场的那个然后自己退出。此时若只说"已启动"，机主看到的是一次
// **成功但其实没留下任何进程**的操作（红线 A2）；说清"交接给了谁"才是事实。
func (p LocalProcess) Instances(id string) ([]Instance, error) {
	s, err := specOf(id)
	if err != nil {
		return nil, err
	}
	ps, err := procinfo.FindByName(s.Process.Exe)
	if err != nil {
		return nil, err
	}
	root := p.root()
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return nil, err
	}
	ownPaths := map[string]bool{}
	if e := led.Entries[id]; e != nil {
		for _, v := range e.Versions {
			dir, err := LocalVersionDir(root, led, id, v)
			if err == nil {
				ownPaths[strings.ToLower(filepath.Join(dir, s.Process.Exe))] = true
			}
		}
	}
	var out []Instance
	for _, x := range ps {
		low := strings.ToLower(x.Path)
		out = append(out, Instance{
			PID: x.PID, ExePath: x.Path,
			Ours:      x.Path != "" && ownPaths[low],
			PathKnown: x.Path != "",
		})
	}
	return out, nil
}

// HostedPid 返回**归墟自己落位那份**的进程号。
//
// 这是"投命令之前先问谁在场"的口径来源：早先一律传 pid=0（不限属主，
// 看见消息窗就投），在只有一份实例时无害，但旧家与归墟的副本同时在场时
// 就会投错对象 —— 而投错的证据（复探窗出现）看着像是成功了（红线 A2）。
//
// 返回值：
//   - pid：在场实例的进程号（**恰好一个**时有效）；
//   - n：按自己落位查到的实例数（0 = 没在跑；>1 = 多个实例在场，此时不猜）。
func (p LocalProcess) HostedPid(id string) (pid uint32, n int) {
	s, err := specOf(id)
	if err != nil {
		return 0, 0
	}
	v, err := p.ActiveVersion(id)
	if err != nil {
		return 0, 0
	}
	pids := p.runningPIDs(s, v)
	if len(pids) != 1 {
		return 0, len(pids)
	}
	return pids[0], 1
}

// ProcessSlot 返回启停位的实现。
func ProcessSlot() ProcessControl { return LocalProcess{} }

// WakeSlot 返回唤窗位的实现。
func WakeSlot() WindowWake { return DataWake{} }
