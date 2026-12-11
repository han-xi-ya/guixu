//go:build windows

// Package procexec 是**起停执行器**：归墟平台层的一个零件。
//
// 为什么需要它：engine 侧的 ProcessControl 说的是"启 / 停 / 还在不在"，
// 这三句话要落成 Win32 动作才作数。落成时有三件必须由平台层拍板的事，
// 每件都对应一条红线，不许留给上层猜：
//
//  1. **拿到 PID**（起的产物）——拿不到就不许编一个（红线 B5 账实相符）。
//     普通路径走 CreateProcess，号一定拿得到；提权路径走 ShellExecuteExW，
//     系统"可能"不还句柄（见 startElevated），那时如实给 PID=0 + ErrNoPID，
//     让上层按路径/进程名自己找回，而不是假装有号。
//  2. **关不掉不许报成功**（红线 A4）——force=false 只发 WM_CLOSE 并等，
//     等不到给 StillAlive；连可发窗都没有给 NoWindowToAsk。
//     NoWindowToAsk 不是失败，是**把"要不要强杀"这个不可逆决定交还给上层**。
//     （参考 旧实现：它的 ProcessAPI 里"温和通道从未落地"，一律硬杀——
//     归墟不许重蹈，优雅/强杀必须分开且优雅失败要说实话。）
//  3. **syscall 收口**——本包是 platform 层，`golang.org/x/sys/windows`
//     只许出现在这里；上层只见 Options/Handle/Result 这几个意图形状。
//
// 为什么不用 os/exec 起进程：os/exec 管的是"我 spawn 的、我收尸的"子进程，
// 而这里的语义是"归墟替你管一个**跨调用、跨重启**的进程"——句柄不留在手里
// （参考 旧实现ProcessImpl 的"按次打开句柄"口径），停的对象随时可能已经
// 是"上一世"留下的号，所以一切按 PID 说话，并配 Handle.Stop 的指纹复核挡 PID 复用。
//
// 创建标志的定夺（每个都写理由，这是 contract 点名的）：
//
//   - CREATE_NEW_PROCESS_GROUP：归墟收到 Ctrl+C/Ctrl+Break 或控制台关闭时，
//     信号**不许连坐**到被管进程。管理器重启/退出等于隐式查杀——红线 A4
//     说的是"不可逆动作先确认"，连带击杀恰恰是没经过确认的杀。
//     GUI 子系统进程本就不接控制台信号，此标志对它们无副作用。
//   - CREATE_NO_WINDOW：归墟本体是无控制台的 GUI 程序，不设此标志，
//     拉起控制台子系统目标会闪一个黑窗（参考 旧实现对控制台后台组件的实证：
//     "若不设置，会弹出黑窗口"）。而且那窗口属主是 conhost，**不是**被管
//     PID——优雅路径本来就"看不见"它，与其留个没人认领的假窗，不如不起。
//
// 已知边界（如实列出，不装看不见）：
//   - 隐藏消息窗通道不在本包：参考 旧实现实证，有些上游程序有不可见的
//     类名消息窗、发 WM_CLOSE 能优雅退——那是 spec 数据驱动的定向投递
//     （msgwin 的职责），本包按 contract 口径只认"可见顶层窗"。
//     托盘无窗应用返回 NoWindowToAsk 不是误诊，是"通用通道无从下手"。
//   - 单实例转发行：有些程序的第二实例把参数转发给老实例后自己退出，
//     Start 拿到的 PID 会是那个短命转发者——存活判定最终仍由上层
//     结合 procinfo 复核，本包只保证"如实报告起停那一刻的事实"。
package procexec

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"guixu/internal/platform/windows/msgwin"
	"guixu/internal/platform/windows/procinfo"
)

var (
	// ErrElevationDeclined 是**用户在 UAC 对话框里点了"否"**（ERROR_CANCELLED=1223）。
	// 它和"启动失败"必须分开：前者是人的决定，可以重试可以放弃；
	// 后者是机器的故障，重试未必有用。混在一起，上层就写不出
	// "您取消了管理员授权"这种指得清原因的话。
	ErrElevationDeclined = errors.New("用户在 UAC 对话框中拒绝了提权")

	// ErrElevationRequired 是目标清单要求管理员、而普通 CreateProcess
	// **直接失败且不代弹 UAC**（ERROR_ELEVATION_REQUIRED=740，旧实现
	// 在 requireAdministrator 目标上的实证）。认出它，上层才敢把
	// Elevate=true 这条出路说给用户。
	ErrElevationRequired = errors.New("目标清单要求以管理员运行，普通启动会被系统直接拒绝（不会代弹 UAC），请改用提权启动")

	// ErrExecutableNotFound 是可执行文件不存在（含 PATH 里找不到裸名）。
	ErrExecutableNotFound = errors.New("找不到可执行文件")

	// ErrAccessDenied 是系统拒绝访问（权限/策略挡了，不是文件不存在）。
	ErrAccessDenied = errors.New("系统拒绝访问")

	// ErrWorkDirInvalid 是 WorkDir 不存在或不是目录（ERROR_DIRECTORY=267）。
	// 起进程前不校验是因为：目录可能在调用瞬间才出现/消失，校验完了
	// 仍然要按系统的说法为准——直接把 267 认出来最诚实。
	ErrWorkDirInvalid = errors.New("工作目录不存在或不是目录")

	// ErrNoPID 是"进程确已受理启动，但拿不到 PID"（提权路径专属，
	// ShellExecuteExW 有时不还进程句柄）。返回 ErrNoPID 时**句柄同时有效**
	// （PID=0 是"无从探活"的记号，不是"没起来"的记号）——口径学 procinfo.Query：
	// 结果与错误同时给，不许为了报错把已知事实吞掉。
	ErrNoPID = errors.New("进程已受理启动但拿不到 PID（不得编造 PID，上层可按路径/进程名找回）")

	// ErrPIDRecycled 是 Handle.Stop 复核发现"这个号如今跑的是别的镜像"。
	// PID 会被复用（参考 旧实现查杀前复核指纹的实证），对不上就**拒杀**，
	// 宁可停不掉，不可杀错人。
	ErrPIDRecycled = errors.New("PID 已被回收复用，与启动时登记的镜像对不上")
)

// Result 是 Stop 的结局。**结局与错误分栏**：error 只说"这件事我做不到"
// （系统层面没走通），Result 说"走到了哪一步、进程现在怎样"。
type Result int

const (
	// ClosedGracefully 已确认退出（经优雅路径确认，或调用时就已不在——
	// 停的意图已满足，如实报"已退"，不冒充"是我关的"）。
	ClosedGracefully Result = iota
	// Killed 强杀且已确认退出。
	Killed
	// StillAlive 尽力了但还活着（不是失败也不是成功——上层据此决定下一步）。
	StillAlive
	// NoWindowToAsk 没有可见顶层窗可发关闭——优雅路径无从下手。
	// 这不是失败：后台进程本就可能无窗。要不要强杀，是上层的决定（红线 A4）。
	NoWindowToAsk
)

// String 让日志"指名道姓"（红线 A4 要求正文说清发生了什么）。
func (r Result) String() string {
	switch r {
	case ClosedGracefully:
		return "已确认退出（优雅路径）"
	case Killed:
		return "已确认退出（强杀）"
	case StillAlive:
		return "尽力后仍在运行"
	case NoWindowToAsk:
		return "无可见顶层窗，优雅关闭无从下手"
	}
	return fmt.Sprintf("未知结果(%d)", int(r))
}

// Options 是 Start 的意图参数。零值合法：继承工作目录、无参数、不提权。
type Options struct {
	// WorkDir 子进程工作目录；空 = 继承归墟自己的。
	WorkDir string
	// Args 传给目标的参数（**不含**可执行文件本身）。每个参数按
	// CommandLineToArgvW 规则加引号，含空格/引号的路径不会散架。
	Args []string
	// Elevate true = 以管理员启动（ShellExecuteExW，verb "runas"，会弹 UAC）。
	Elevate bool
}

// Handle 是一次成功启动的凭据。
//
// 句柄里**没有 Win32 内核句柄**——归墟按 PID 跨调用管理，不攥着句柄不放
// （攥着句柄 = 替被管进程续命对象，还会把权限上下文冻在起它的那一刻）。
type Handle struct {
	// PID 进程号。0 是诚实的"拿不到"（仅提权路径可能出现，伴随 ErrNoPID），
	// **不是**"没起来"。
	PID uint32
	// ExePath 启动时登记的镜像路径。正常来自 QueryFullProcessImageName
	// （系统实测）；提权路径或个别权限场景读不到实测时，退回**启动请求的
	// 绝对路径**——所以它的口径是"登记路径"，用作 PID 复用复核的依据，
	// 不许当"此刻镜像"的实测值用（要实测就 procinfo.Query）。
	ExePath string
}

// Start 起一个进程并返回句柄。
//
//   - 普通路径：CreateProcessW，CREATE_NEW_PROCESS_GROUP|CREATE_NO_WINDOW
//     （理由见包注释），成功必带 PID。
//   - 提权路径（Elevate=true）：ShellExecuteExW verb "runas" +
//     SEE_MASK_NOCLOSEPROCESS，尽力取回 PID；取不到返回 (句柄, ErrNoPID)，
//     句柄可用（PID=0），**绝不编一个号**。
//   - 用户在 UAC 点"否"：返回包装 ErrElevationDeclined 的错误，
//     不混入普通启动失败。
//
// 失败必带原因（找不到文件 / 目录无效 / 拒绝访问 / 需提权 / 被用户拒绝），
// 且此时**没有**进程被起——不留孤儿。
func Start(exePath string, o Options) (*Handle, error) {
	resolved, err := resolveExe(exePath)
	if err != nil {
		return nil, err
	}
	if o.Elevate {
		return startElevated(resolved, o)
	}
	return startDirect(resolved, o)
}

// resolveExe 把输入归一成绝对路径：裸名走 PATH 查找（LookPath 顺带按
// 系统规则补 .exe），找不到**报错**，不许拿原名硬试让 CreateProcess 报
// 一个说不清来源的错。
func resolveExe(exePath string) (string, error) {
	if strings.TrimSpace(exePath) == "" {
		return "", errors.New("procexec: 可执行文件路径为空")
	}
	if filepath.IsAbs(exePath) {
		return exePath, nil
	}
	p, err := exec.LookPath(exePath)
	if err != nil {
		return "", fmt.Errorf("%w：%q 在 PATH 中找不到（%v）", ErrExecutableNotFound, exePath, err)
	}
	if !filepath.IsAbs(p) {
		if abs, aerr := filepath.Abs(p); aerr == nil {
			p = abs
		}
	}
	return p, nil
}

// startDirect 是普通 CreateProcess 路径。
func startDirect(exePath string, o Options) (*Handle, error) {
	cmdLine, err := windows.UTF16PtrFromString(buildCommandLine(exePath, o.Args))
	if err != nil {
		return nil, fmt.Errorf("命令行无法编码（多半是含 NUL 字符的参数）：%w", err)
	}
	var dir *uint16
	if o.WorkDir != "" {
		if dir, err = windows.UTF16PtrFromString(o.WorkDir); err != nil {
			return nil, fmt.Errorf("工作目录无法编码：%w", err)
		}
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	// appName 传 nil：让系统解析命令行首 token（已按 MSVCRT 规则加引号），
	// argv[0] 与被执行的镜像天然一致。
	// 不继承句柄、不注入环境：被管进程用系统给新进程的默认环境，
	// 归墟自己的管道/文件句柄不许渗进去（渗了就是"关不干净的依赖"）。
	err = windows.CreateProcess(
		nil, cmdLine, nil, nil, false,
		windows.CREATE_NEW_PROCESS_GROUP|windows.CREATE_NO_WINDOW,
		nil, dir, &si, &pi,
	)
	if err != nil {
		return nil, startError(exePath, err)
	}
	exe := imageOf(pi.Process, exePath)
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process) // 句柄不留存，见 Handle 注释
	return &Handle{PID: pi.ProcessId, ExePath: exe}, nil
}

// ShellExecuteExW 的常量（x/sys/windows 未导出这套，本包自带定义）。
const (
	seeMaskNoCloseProcess = 0x00000040 // 要求系统还回进程句柄（拿 PID 的前提）
	swShowNormal          = 1
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

// shellExecuteInfo 是 SHELLEXECUTEINFOW 的镜像布局（amd64：112 字节；
// 386：60 字节——Go 字段对齐规则与 C 一致，测试里用 unsafe.Sizeof 钉死，
// 布局错一个字段就是内存互踩，旧实现键类型错位的教训同类）。
type shellExecuteInfo struct {
	cbSize     uint32
	fMask      uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	nShow      int32
	hInstApp   uintptr
	lpIDList   uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	hIcon      uintptr // 与 hMonitor 是联合体，本包不用
	hProcess   windows.Handle
}

// startElevated 走 ShellExecuteExW(verb="runas")——这是**唯一**能让系统
// 代弹 UAC 的正规姿势（CreateProcess 对 requireAdministrator 清单只会报
// 740，不弹框）。
//
// lpParameters 是**参数串**不是 shell 命令行（不含 exe 自身），逐参加引号——
// 参考 旧实现审查实证："调用方不得传 shell 字符串"，防止参数里藏元字符。
// 已知边界：提权路径拿不到 CREATE_NO_WINDOW 等价物，控制台子系统目标会
// 带一个由宿主控制台显示的窗口；GUI 目标不受影响。
func startElevated(exePath string, o Options) (*Handle, error) {
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return nil, err
	}
	file, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return nil, fmt.Errorf("路径无法编码：%w", err)
	}
	var params, dir *uint16
	if len(o.Args) > 0 {
		if params, err = windows.UTF16PtrFromString(buildParameters(o.Args)); err != nil {
			return nil, fmt.Errorf("参数无法编码：%w", err)
		}
	}
	if o.WorkDir != "" {
		if dir, err = windows.UTF16PtrFromString(o.WorkDir); err != nil {
			return nil, fmt.Errorf("工作目录无法编码：%w", err)
		}
	}
	sei := shellExecuteInfo{
		fMask:      seeMaskNoCloseProcess,
		verb:       verb,
		file:       file,
		parameters: params,
		directory:  dir,
		nShow:      swShowNormal,
	}
	sei.cbSize = uint32(unsafe.Sizeof(sei))
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		if callErr == nil {
			// BOOL=FALSE 却没错误码：只报事实，不编原因。
			return nil, fmt.Errorf("以管理员启动 %s 失败：ShellExecuteEx 拒绝受理且未给出错误码", exePath)
		}
		return nil, startError(exePath, callErr)
	}
	if sei.hProcess == 0 {
		// 受理了但不还句柄：如实交回"无号句柄"，让上层找回，不谎报也不谎败。
		return &Handle{PID: 0, ExePath: exePath},
			fmt.Errorf("以管理员启动 %s：系统已受理，但未返回进程句柄，%w", exePath, ErrNoPID)
	}
	pid, _ := windows.GetProcessId(sei.hProcess) // 失败得 0，下面按"拿不到"走同一诚实分支
	exe := imageOf(sei.hProcess, exePath)
	windows.CloseHandle(sei.hProcess)
	if pid == 0 {
		return &Handle{PID: 0, ExePath: exe},
			fmt.Errorf("以管理员启动 %s：进程已起，但 GetProcessId 未给号，%w", exePath, ErrNoPID)
	}
	return &Handle{PID: pid, ExePath: exe}, nil
}

// startError 把启动失败的 Win32 错误码翻成说得清的口径。
func startError(exePath string, err error) error {
	var errno windows.Errno
	if errors.As(err, &errno) {
		if sent := mapStartErr(errno); sent != nil {
			return fmt.Errorf("启动 %s 失败：%w（win32 错误码 %d）", exePath, sent, errno)
		}
	}
	return fmt.Errorf("启动 %s 失败：%w", exePath, err)
}

// mapStartErr 是**纯函数**：Win32 错误码 → 本包哨兵错误；认不出返回 nil
// （调用方保留原始错误，不编原因）。抽出来的原因：提权被拒这条路径
// 没法在测试里真弹 UAC（不可自动化），但"错误码→哨兵"的映射可以钉死。
func mapStartErr(code windows.Errno) error {
	switch code {
	case windows.ERROR_CANCELLED: // 1223 —— UAC 里点了"否"
		return ErrElevationDeclined
	case windows.ERROR_ELEVATION_REQUIRED: // 740，CreateProcess 对提权清单目标
		return ErrElevationRequired
	case windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND:
		return ErrExecutableNotFound
	case windows.ERROR_ACCESS_DENIED:
		return ErrAccessDenied
	case windows.ERROR_DIRECTORY: // 267
		return ErrWorkDirInvalid
	}
	return nil
}

// imageOf 读进程的实测镜像路径；读不到退回启动请求路径（口径见 Handle.ExePath）。
// 用 QueryFullProcessImageName 而非 procinfo 是因为此刻手里已有有效句柄，
// 再按 PID 开一次属多余；权限降级（LIMITED）口径参考 旧实现与 procinfo 的实证。
func imageOf(h windows.Handle, fallback string) string {
	var buf [windows.MAX_LONG_PATH]uint16
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return fallback
	}
	if s := windows.UTF16ToString(buf[:size]); s != "" {
		return s
	}
	return fallback
}

// Alive 按 PID 探活。实现委托 procinfo.IsAlive（Toolhelp 快照，只问在不在，
// 不追问详情）——归墟里"在不在"只许有一个口径。
func Alive(pid uint32) bool { return procinfo.IsAlive(pid) }

// Stop 停一个进程。**唯一允许强杀本包以外决定权的地方是 force 参数本身**——
// force=true 代表上层已经按红线 A4 确认过；本包不自作主张升级路径。
//
// 语义（wait = 等待退出的耐心总时长；wait<=0 = 只探一次不空等）：
//   - 调用时进程已不在 → (ClosedGracefully, nil)。停的意图已满足；
//     幂等：对同一 PID 重复 Stop 永远安全。
//   - force=false：给该 PID 的**所有可见顶层窗**发 WM_CLOSE 并等 wait。
//     没有可见窗 → (NoWindowToAsk, nil)——优雅路径无从下手，是事实不是故障，
//     强杀与否请上层决定（红线 A4）；关不掉 → (StillAlive, nil)，**不报成功**。
//   - force=true：OpenProcess(TERMINATE|SYNCHRONIZE) → TerminateProcess →
//     等确认。确认退出 → (Killed, nil)；超耐心 → (StillAlive, nil)。
//   - 系统层面做不到（开不了句柄、杀不动）→ (StillAlive, err)，错误说原因。
func Stop(pid uint32, force bool, wait time.Duration) (Result, error) {
	if pid == 0 {
		return StillAlive, errors.New("procexec: PID 0 不是有效进程号，不是可停对象")
	}
	if wait < 0 {
		wait = 0
	}
	if !procinfo.IsAlive(pid) {
		return ClosedGracefully, nil // 已经不在了：意图满足，不冒充"是我关的"
	}
	if force {
		return forceStop(pid, wait)
	}
	return gracefulStop(pid, wait)
}

var (
	modUser32Ask        = windows.NewLazySystemDLL("user32.dll")
	procIsWindowVisible = modUser32Ask.NewProc("IsWindowVisible")
)

// gracefulStop 走"问一问"的路：WM_CLOSE 发给它的所有可见顶层窗。
// 枚举复用 msgwin.EnumTopWindows（包级静态回调——自己 NewCallback 会烧
// 回调槽，旧实现用真崩换来的教训）；可见性判据 msgwin 未导出，这里只补
// 一个纯查询 proc，不建第二个回调。
func gracefulStop(pid uint32, wait time.Duration) (Result, error) {
	var posted, visible int
	// 先发窗（句柄后开也无妨：等的是"这个号消失"）。
	msgwin.EnumTopWindows(func(hwnd uintptr, owner uint32) bool {
		if owner != pid {
			return true
		}
		if v, _, _ := procIsWindowVisible.Call(hwnd); v == 0 {
			return true // 不可见窗不在"问"的对象之列（口径见包注释）
		}
		visible++
		if msgwin.Post(hwnd, msgwin.WMClose, 0) {
			posted++
		}
		return true
	})
	if visible == 0 {
		return NoWindowToAsk, nil
	}
	if posted == 0 {
		// 有窗但一条都没投进去（多半 UIPI 拦了）：尽力过，如实说还活着。
		return StillAlive, fmt.Errorf("向 PID %d 的 %d 个可见顶层窗投递 WM_CLOSE 全部失败（可能被 UIPI 拦截）", pid, visible)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		h = 0 // 等不了事件就退回轮询进程表，不算失败
	} else {
		defer windows.CloseHandle(h)
	}
	if waitedGone(h, pid, wait) {
		return ClosedGracefully, nil
	}
	return StillAlive, nil
}

// forceStop 是确认后的一击。先开 TERMINATE|SYNCHRONIZE 句柄：
// SYNCHRONIZE 让"确认退出"走内核事件而不是轮询进程表——轮询有 PID 复用
// 的窗口期，句柄绑的是进程对象本身，不会认错人。
func forceStop(pid uint32, wait time.Duration) (Result, error) {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return StillAlive, fmt.Errorf("打不开 PID %d 的终止句柄（进程可能存在但权限/保护不允许）：%w", pid, err)
	}
	defer windows.CloseHandle(h)
	if err := windows.TerminateProcess(h, 1); err != nil {
		if !procinfo.IsAlive(pid) {
			return ClosedGracefully, nil // 竞争窗口：它自己先退了，不冒功也不谎败
		}
		return StillAlive, fmt.Errorf("TerminateProcess 未能结束 PID %d：%w", pid, err)
	}
	if waitedGone(h, pid, wait) {
		return Killed, nil
	}
	return StillAlive, nil
}

// waitedGone 等进程消失。h!=0 优先用内核事件（权威）；
// 事件等不动（出错/无句柄）再轮询进程表兜底。
func waitedGone(h windows.Handle, pid uint32, wait time.Duration) bool {
	if h != 0 {
		ms := uint32(0)
		if wait > 0 {
			if d := wait.Milliseconds(); d < int64(^uint32(0)) {
				ms = uint32(d)
			} else {
				ms = ^uint32(0)
			}
		}
		if ev, err := windows.WaitForSingleObject(h, ms); err == nil && ev == windows.WAIT_OBJECT_0 {
			return true
		}
	}
	return pollGone(pid, wait)
}

// pollGone 轮询进程表判死。80ms 节奏沿用 msgwin 等待窗口的同款实证节奏，
// 更快只是烧 CPU。
func pollGone(pid uint32, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		if !procinfo.IsAlive(pid) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(80 * time.Millisecond)
	}
}

// Alive 报告句柄所指进程是否还在。PID=0 的句柄（提权未拿到号）恒 false——
// 那是"无从探活"，调用方别折成"确定不在"来汇报；要确实在不在，按路径找 procinfo。
func (h *Handle) Alive() bool {
	return h != nil && Alive(h.PID)
}

// Stop 停句柄所指进程，比包级 Stop 多一步 **PID 复用复核**：
// 起它到停它之间可能隔着天（跨重启的接管场景），号可能已经易主。
// 镜像路径对不上就拒停（ErrPIDRecycled），宁可停不掉不可杀错。
// 实测路径读不到时不拦——按当前状态交给包级 Stop 说话（拦它是把
// "看不见"折成"不对"，procinfo 立的口径）。
func (h *Handle) Stop(force bool, wait time.Duration) (Result, error) {
	if h == nil {
		return StillAlive, errors.New("procexec: 空句柄")
	}
	if h.PID == 0 {
		return StillAlive, fmt.Errorf("%w：句柄无号，停不了，也不许拿别的进程凑数", ErrNoPID)
	}
	if h.ExePath != "" {
		if p, err := procinfo.Query(h.PID); err == nil && p.Path != "" &&
			!strings.EqualFold(p.Path, h.ExePath) {
			return StillAlive, fmt.Errorf("%w：PID %d 现跑的是 %q，与登记的 %q 对不上",
				ErrPIDRecycled, h.PID, p.Path, h.ExePath)
		}
	}
	return Stop(h.PID, force, wait)
}

// buildCommandLine 拼 CreateProcessW 的命令行：首 token 是加引号的 exe，
// 后随逐参加引号的 Args。引号规则按 CommandLineToArgvW 的逆运算
// （MSVCRT 规则）：含空格/制表/引号才加引，引号前的反斜杠串要翻倍再补一。
func buildCommandLine(exePath string, args []string) string {
	var b strings.Builder
	b.WriteString(quoteArg(exePath))
	for _, a := range args {
		b.WriteByte(' ')
		b.WriteString(quoteArg(a))
	}
	return b.String()
}

// buildParameters 拼 ShellExecuteEx 的 lpParameters：只有参数，不含 exe。
func buildParameters(args []string) string {
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(quoteArg(a))
	}
	return b.String()
}

// quoteArg 是 Go 标准库 os/exec 内部同一套 MSVCRT 引号规则的自持实现
// （标准库那份不导出）。规则：无特殊字符原样；否则外层加引号，
// 串中每个 " 之前的反斜杠全部翻倍并再加一个 \"。
func quoteArg(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\v\"") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	bs := 0
	for i := range len(s) { // 按字节扫：目标字符全是 ASCII，UTF-8 多字节序列原样通过
		switch c := s[i]; c {
		case '\\':
			bs++
		case '"':
			b.WriteString(strings.Repeat(`\`, bs*2+1))
			bs = 0
			b.WriteByte('"')
		default:
			b.WriteString(strings.Repeat(`\`, bs))
			bs = 0
			b.WriteByte(c)
		}
	}
	b.WriteString(strings.Repeat(`\`, bs*2))
	b.WriteByte('"')
	return b.String()
}
