package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/procjob"
	"guixu/internal/spec"
)

var piikHTTP = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func piikAddress(port uint16) string { return "127.0.0.1:" + strconv.Itoa(int(port)) }
func piikProbe(ctx context.Context, port uint16, pid uint32) bool {
	rows, err := releaseEndpoints(port)
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.protocol != "TCP" || r.state != 2 || r.pid != pid || r.local.String() != piikAddress(port) {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, "GET", "http://"+piikAddress(port)+"/", nil)
		if err != nil {
			return false
		}
		resp, err := piikHTTP.Do(req)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode >= 200 && resp.StatusCode < 300
	}
	return false
}
func piikWait(ctx context.Context, exited <-chan struct{}, probe func(context.Context) bool) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-exited:
			return errors.New("服务已退出")
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if probe(ctx) {
			return nil
		}
		select {
		case <-ticker.C:
		case <-exited:
			return errors.New("服务已退出")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func piikAvailable(port uint16) error {
	if port == 0 {
		return errors.New("端口不能为零")
	}
	l, err := net.Listen("tcp4", piikAddress(port))
	if err != nil {
		return fmt.Errorf("本机端口 %d 不可用，未启动：%w", port, err)
	}
	return l.Close()
}

type piikChild struct {
	pid    uint32
	port   uint16
	input  io.WriteCloser
	exited chan struct{}
	// job 是孤儿安全网：宿主被强杀时内核顺手清掉 Piik 全家（含它未来的
	// cloudflared 孩子——job 成员的后代自动继承）。建不出来时为 nil，降级现状。
	job *procjob.Job
}

func piikLaunch(ctx context.Context, port uint16) (*piikChild, error) {
	return piikLaunchAt(ctx, port, dataroot.Root(), "")
}

// piikLANAddress 从活跃局域网链路里定出要递给 Piik --lan-address 的地址。
// 规则（宁可不替它选，也不猜）：
//   - ≤1 张：返回空串不带参数——Piik 自己就能起，老行为一字不动；
//   - 恰好一张非虚拟口（vEthernet/WSL/Hyper-V/TAP 这类名字算虚拟）：选它，
//     这是"真局域网 + 虚拟化网卡"的常态；
//   - 多张真实口或全虚拟：如实报错列候选，交机主处置（红线：不静默猜）。
func piikLANAddress(links []lanLink) (string, error) {
	if len(links) <= 1 {
		return "", nil
	}
	var real []lanLink
	for _, l := range links {
		if !virtualAdapterName(l.name) {
			real = append(real, l)
		}
	}
	if len(real) == 1 {
		return real[0].local.String(), nil
	}
	cands := make([]string, 0, len(links))
	for _, l := range links {
		cands = append(cands, fmt.Sprintf("%s=%s", l.name, l.local))
	}
	if len(real) == 0 {
		return "", fmt.Errorf("Piik 局域分享需要一张真实网卡，活跃地址里只有虚拟口（%s）；接上局域网再试，或改用公网链接模式", strings.Join(cands, ", "))
	}
	return "", fmt.Errorf("多张真实网卡同时活跃（%s），Piik 无法定夺分享哪张；停用其余网卡后重试", strings.Join(cands, ", "))
}

func virtualAdapterName(name string) bool {
	n := strings.ToLower(name)
	for _, pat := range [...]string{"vethernet", spec.FeatureWSL, "hyper-v", "hyperv", "tap", "vmnet", "vmware", "virtualbox", "loopback", "holographic", "virtual"} {
		if strings.Contains(n, pat) {
			return true
		}
	}
	return false
}

func piikLaunchAt(ctx context.Context, port uint16, root, version string) (*piikChild, error) {
	if err := piikAvailable(port); err != nil {
		return nil, err
	}
	s, _ := spec.Get(spec.AppPiik)
	var child *piikChild
	err := ledger.WithOwnWrite(root, func(b *ledger.OwnLedger) error {
		e := b.Entries[s.ID]
		if e == nil || e.ActiveVersion == "" {
			return errors.New("请先在版本管理中安装 Piik 并设为生效")
		}
		if version != "" && engine.NormalizeVersion(version) != e.ActiveVersion {
			return errors.New("指定版本不是当前生效版本，请先在版本管理中切换")
		}
		dir, err := engine.LocalVersionDir(root, b, s.ID, e.ActiveVersion)
		if err != nil {
			return err
		}
		state, err := (engine.LocalProcess{OwnRoot: root}).Presence(s.ID)
		if err != nil {
			return err
		}
		if len(state.Instances) > 0 {
			return errors.New("已有 Piik 实例，请先退出；归墟不会接管")
		}
		if err := dataroot.MigrateFeatureData(root, s.ID); err != nil {
			return fmt.Errorf("Piik 数据未搬完：%w", err)
		}
		data := dataroot.FeatureDataDirIn(root, s.ID)
		logs := filepath.Join(data, "logs")
		if err := os.MkdirAll(logs, 0700); err != nil {
			return err
		}
		args := []string{"--local", "--port", strconv.Itoa(int(port)), "--config", filepath.Join(data, "client.json"), "--log-dir", logs}
		// Piik 2.9 起：多张局域网同时活跃时它**拒起**，要显式 --lan-address。
		// 枚举失败就退回不带（单网卡机器行为不变），带得出唯一真实网卡就替它选。
		if links, lerr := lanLinks(); lerr == nil {
			lanAddr, perr := piikLANAddress(links)
			if perr != nil {
				return perr
			}
			if lanAddr != "" {
				args = append(args, "--lan-address", lanAddr)
			}
		}
		cmd := exec.CommandContext(ctx, filepath.Join(dir, s.Process.Exe), args...)
		cmd.Dir = dir
		// piik-app 是控制台子系统：不藏窗口，从 GUI 起它就会弹一个黑框。
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Env = append(cmd.Environ(), "PIIK_CLIENT_GATE_NO_BROWSER=true")
		child, err = startPiikChild(cmd, port)
		return err
	})
	return child, err
}

func startPiikChild(cmd *exec.Cmd, port uint16) (*piikChild, error) {
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// 上下文取消（关窗 / Ctrl+C）时走 Piik 自己的 stdin 停止协议（实测 ≤3s 干净退出），
	// 而不是默认的平台硬杀；8 秒不认再交回 exec 兜底 Kill。
	cmd.Cancel = func() error {
		_, err := input.Write([]byte("\n"))
		return err
	}
	cmd.WaitDelay = 8 * time.Second
	// job 必须在进程出生前就位、出生后立刻挂上；系统禁用（如老式嵌套
	// job 策略）时静默降级——安全网缺失不该阻断启动。
	job, _ := procjob.Start()
	if err := cmd.Start(); err != nil {
		if job != nil {
			_ = job.Close()
		}
		input.Close()
		return nil, err
	}
	if job != nil {
		if err := job.Assign(uint32(cmd.Process.Pid)); err != nil {
			_ = job.Close()
			job = nil
		}
	}
	p := &piikChild{pid: uint32(cmd.Process.Pid), port: port, input: input, exited: make(chan struct{}), job: job}
	go func() {
		cmd.Wait()
		// 直子已死；关句柄把 job 里可能还在的孙子（tunnel 等）一并清掉。
		_ = p.job.Close()
		close(p.exited)
	}()
	return p, nil
}

func piikConsole(life context.Context, inv *app.Invalidator) func(ui.C) {
	return piikConsoleWith(life, inv, "8787", piikLaunch, app.OpenURL)
}

func piikConsoleWith(life context.Context, inv *app.Invalidator, portText string,
	launch func(context.Context, uint16) (*piikChild, error),
	openURL func(string) error) func(ui.C) {
	status := "尚未启动"
	var child *piikChild
	var busy, ready bool
	return func(c ui.C) {
		ui.Text(c, "本机服务").Bold()
		ui.Wrap(c, status).Muted()
		ui.TextField(c.Key("port"), &portText, "本机服务端口", "8787")
		var start, retry, open, stop bool
		ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			start = ui.Button(c.Key("start"), "启动本机服务").Disabled(busy || child != nil).Clicked()
			retry = child != nil && !ready && ui.Button(c.Key("retry"), "重新检测就绪状态").Outline().Disabled(busy).Clicked()
			open = ui.Button(c.Key("open"), "打开管理页").Outline().Disabled(!ready || busy || child == nil).Clicked()
			stop = ui.Button(c.Key("stop"), "停止本次启动的服务").Ghost().Disabled(child == nil || busy).Clicked()
		})
		if start {
			n, err := strconv.ParseUint(portText, 10, 16)
			if err != nil || n == 0 {
				status = "请输入 1–65535 的端口"
				return
			}
			busy = true
			status = "正在检查版本和端口…"
			go func() {
				p, err := launch(life, uint16(n))
				if err != nil {
					inv.Post(func() { busy = false; status = err.Error() })
					return
				}
				inv.Post(func() {
					child = p
					busy = false
					status = fmt.Sprintf("PID %d 已启动，等待本机管理页…", p.pid)
				})
				ctx, cancel := context.WithTimeout(life, 15*time.Second)
				err = piikWait(ctx, p.exited, func(ctx context.Context) bool { return piikProbe(ctx, p.port, p.pid) })
				cancel()
				inv.Post(func() {
					if child != p || busy {
						return
					}
					ready = err == nil
					if ready {
						status = "本机服务已就绪：http://" + piikAddress(p.port)
						go openURL("http://" + piikAddress(p.port) + "/")
					} else {
						status = "服务未就绪：" + err.Error()
					}
				})
				<-p.exited
				inv.Post(func() {
					if child == p {
						child = nil
						busy = false
						ready = false
						status = "服务进程已退出"
					}
				})
			}()
		}
		if retry || open {
			p := child
			busy = true
			go func() {
				ok := piikProbe(life, p.port, p.pid)
				inv.Post(func() {
					if child != p {
						return
					}
					busy = false
					ready = ok
					if !ok {
						status = "服务当前不可访问，请检查进程和日志"
						return
					}
					url := "http://" + piikAddress(p.port) + "/"
					status = "本机服务已就绪：" + url
					if open {
						if err := openURL(url); err != nil {
							status = err.Error()
						}
					}
				})
			}()
		}
		if stop {
			p := child
			busy = true
			ready = false
			status = "正在等待服务退出…"
			go func() {
				_, err := io.WriteString(p.input, "\n")
				select {
				case <-p.exited:
					return
				case <-time.After(8 * time.Second):
				}
				inv.Post(func() {
					if child == p {
						busy = false
						status = "未确认退出，不会自动强杀"
						if err != nil {
							status += "：" + err.Error()
						}
					}
				})
			}()
		}
	}
}
