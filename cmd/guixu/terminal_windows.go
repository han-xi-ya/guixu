package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/platform/windows/conpty"
	"guixu/internal/spec"
	"guixu/internal/terminalweb"
	gx "guixu/internal/ui"
)

const terminalAddress = "guixuterm://local/index.html"
const terminalSessionLimit = 6

type terminalInput struct {
	Type string `json:"type"`
	Data string `json:"data"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}
type terminalOutput struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Code uint32 `json:"code"`
}
type terminalStart struct {
	session *conpty.Session
	err     error
}
type terminalRun struct {
	tabLabel, dir, errText       string
	ctx                          context.Context
	cancel                       context.CancelFunc
	view                         *app.WebView
	started                      chan terminalStart
	output                       chan []byte
	input                        chan string
	resize                       chan [2]int
	finished                     chan uint32
	session                      *conpty.Session
	awaiting, eof, ready, exited bool
	size                         [2]int
	code                         uint32
	stopLoad                     func() bool
}

type terminalPage struct {
	life             context.Context
	inv              *app.Invalidator
	web              app.WebHost
	environment      func() ([]string, error)
	profiles         []aiCLITab
	profilesDone     chan []aiCLITab
	checkingProfiles bool
	workers          sync.WaitGroup
	runs             []*terminalRun
	active           *terminalRun
	next             uint64
	errText          string
	picking          bool
}

func newTerminalPage(life context.Context, inv *app.Invalidator, environment func() ([]string, error)) *terminalPage {
	return &terminalPage{life: life, inv: inv, environment: environment, profilesDone: make(chan []aiCLITab, 1)}
}

func (p *terminalPage) pick(profile, label string, navigate func()) {
	if p.picking {
		return
	}
	if p.atLimit(navigate) {
		return
	}
	p.picking = true
	go func() {
		dir, err := app.OpenDirectory(app.OpenDirectoryOptions{Title: "选择终端工作目录"})
		p.inv.Post(func() {
			p.picking = false
			if errors.Is(err, app.ErrCanceled) {
				return
			}
			if err != nil {
				p.errText = "无法选择目录：" + err.Error()
				p.inv.Invalidate()
				if navigate != nil {
					navigate()
				}
				return
			}
			p.checkProfiles()
			p.start(profile, label, dir)
			if navigate != nil {
				navigate()
			}
		})
	}()
}

func (p *terminalPage) checkProfiles() {
	if p.environment == nil || p.checkingProfiles {
		return
	}
	p.checkingProfiles = true
	go func() {
		var profiles []aiCLITab
		if env, err := p.environment(); err == nil {
			if terminalGitBash(env) != "" {
				profiles = append(profiles, aiCLITab{gitBashProfile, "Git Bash"})
			}
			for _, tab := range aiCLITabs {
				if terminalAIPath(env, tab.id) != "" {
					profiles = append(profiles, tab)
				}
			}
		}
		p.profilesDone <- profiles
		p.inv.Invalidate()
	}()
}

func (p *terminalPage) atLimit(navigate func()) bool {
	if len(p.runs) < terminalSessionLimit {
		return false
	}
	p.errText = fmt.Sprintf("已打开 %d 个会话，请先关闭一个。", terminalSessionLimit)
	if navigate != nil {
		navigate()
	}
	p.inv.Invalidate()
	return true
}

func (p *terminalPage) start(profile, label, dir string) {
	if p.life.Err() != nil || p.atLimit(nil) {
		return
	}
	ctx, cancel := context.WithCancel(p.life)
	r := &terminalRun{ctx: ctx, cancel: cancel, started: make(chan terminalStart, 1), output: make(chan []byte, 2), input: make(chan string, 32), resize: make(chan [2]int, 1), finished: make(chan uint32, 1)}
	p.next++
	r.tabLabel, r.dir = fmt.Sprintf("%d · %s", p.next, label), dir
	p.runs = append(p.runs, r)
	p.active, p.errText = r, ""
	config := app.WebViewConfig{
		URL:       terminalAddress,
		Scheme:    &app.WebScheme{Name: "guixuterm", Respond: terminalweb.Respond},
		Ephemeral: true, BridgeMainFrameOnly: true,
		Navigate: func(n app.WebNavigation) bool { return n.MainFrame && n.URL == terminalAddress && !r.ready },
		OnMessage: func(text string) {
			if r.ctx.Err() == nil {
				p.receive(r, profile, text)
			}
		},
		OnLoad: func(event app.WebLoad) {
			if r.ctx.Err() == nil && event.Phase == app.WebLoadFinished && event.Code != app.WebLoadNoError {
				p.webFailure(r, "无法加载终端界面："+event.Description)
			}
		},
		OnProcessFailed: func(app.WebProcessFailure) { p.webFailure(r, "终端界面已停止，终端会话已关闭。") },
	}
	view, err := p.web.Open(config)
	if err != nil {
		p.fail(r, "无法打开内置终端（需要 WebView2 运行时）："+err.Error())
		return
	}
	if r.ctx.Err() != nil {
		view.Close()
		return
	}
	r.view = view
	r.stopLoad = time.AfterFunc(10*time.Second, func() {
		p.inv.Post(func() {
			if r.ctx.Err() == nil && !r.ready {
				p.fail(r, "终端界面初始化超时。")
			}
		})
	}).Stop
	p.inv.Invalidate()
}

// Dispose the controller after WebView2 returns from its native callback.
func (p *terminalPage) webFailure(r *terminalRun, message string) {
	if r.ctx.Err() != nil {
		return
	}
	p.inv.Post(func() {
		if r.ctx.Err() == nil {
			p.fail(r, message)
		}
	})
}

func (p *terminalPage) selectRun(r *terminalRun) {
	if r == p.active {
		return
	}
	p.active = r
	p.inv.Post(func() {
		if p.active == r && r.view != nil {
			r.focus()
		}
	})
}

func (r *terminalRun) focus() {
	r.view.Focus()
	sendTerminal(r.view, terminalOutput{Type: "focus"})
}

func (p *terminalPage) close(r *terminalRun) {
	for i, run := range p.runs {
		if run != r {
			continue
		}
		p.runs = slices.Delete(p.runs, i, i+1)
		if p.active == r {
			p.active = nil
			if len(p.runs) > 0 {
				p.selectRun(p.runs[min(i, len(p.runs)-1)])
			}
		}
		r.closeView()
		p.errText = ""
		p.inv.Invalidate()
		return
	}
}

func (r *terminalRun) closeView() {
	if r.stopLoad != nil {
		r.stopLoad()
	}
	r.cancel()
	if r.view != nil {
		r.view.Close()
		r.view = nil
	}
}

// The native window has already disposed the web view; just cancel process I/O.
func (p *terminalPage) cancelRuns() {
	for _, r := range p.runs {
		if r.stopLoad != nil {
			r.stopLoad()
		}
		r.cancel()
	}
}

// shutdown runs after the window loop has stopped, when no more sessions can start.
func (p *terminalPage) shutdown() { p.workers.Wait() }

func (p *terminalPage) fail(r *terminalRun, message string) {
	r.errText = message
	r.closeView()
	p.inv.Invalidate()
}

func (p *terminalPage) startProcess(ctx context.Context, profile, dir string, size [2]int) (*conpty.Session, error) {
	env, err := p.environment()
	if err != nil {
		return nil, fmt.Errorf("读取 Windows 环境变量：%w", err)
	}
	cmd, err := terminalCommandFor(env, profile)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return conpty.Start(cmd.exe, dir, cmd.args, cmd.env, size[0], size[1])
}

func (p *terminalPage) receive(r *terminalRun, profile, text string) {
	if len(text) > 512<<10 {
		p.webFailure(r, "终端输入超过大小限制。")
		return
	}
	var m terminalInput
	if json.Unmarshal([]byte(text), &m) != nil {
		return
	}
	switch m.Type {
	case "ready", "resize":
		if m.Cols < 2 || m.Cols > 500 || m.Rows < 1 || m.Rows > 300 {
			return
		}
		size := [2]int{m.Cols, m.Rows}
		r.size = size
		if m.Type == "ready" && !r.ready {
			r.ready = true
			if r.stopLoad != nil {
				r.stopLoad()
			}
			dir := r.dir
			p.workers.Add(1)
			go p.serve(r, profile, dir, size)
		} else if r.session != nil && !r.exited {
			queueTerminalSize(r, size)
		}
	case "input":
		if r.session == nil || r.exited || m.Data == "" {
			return
		}
		select {
		case r.input <- m.Data:
		default:
			p.webFailure(r, "终端未能及时接收输入，会话已关闭。")
		}
	case "ack":
		if r.awaiting {
			r.awaiting = false
			p.inv.Invalidate()
		}
	}
}

func queueTerminalSize(r *terminalRun, size [2]int) {
	select {
	case <-r.resize:
	default:
	}
	r.resize <- size
}

func (p *terminalPage) serve(r *terminalRun, profile, dir string, size [2]int) {
	defer p.workers.Done()
	if r.ctx.Err() != nil {
		return
	}
	session, err := p.startProcess(r.ctx, profile, dir, size)
	if err != nil {
		r.started <- terminalStart{err: err}
		p.inv.Invalidate()
		return
	}
	defer session.Close()
	r.started <- terminalStart{session: session}
	p.inv.Invalidate()
	p.runTerminalIO(r, session)
}

func (p *terminalPage) runTerminalIO(r *terminalRun, s *conpty.Session) {
	ioCtx, stop := context.WithCancel(r.ctx)
	defer stop()
	go func() { <-ioCtx.Done(); s.Close() }()
	go func() {
		for {
			select {
			case <-ioCtx.Done():
				return
			case text := <-r.input:
				if _, err := io.WriteString(s, text); err != nil {
					return
				}
			}
		}
	}()
	go func() {
		for {
			select {
			case <-ioCtx.Done():
				return
			case size := <-r.resize:
				_ = s.Resize(size[0], size[1])
			}
		}
	}()
	buf := make([]byte, 16<<10)
	var readErr error
	for {
		n, err := s.Read(buf)
		if n > 0 {
			select {
			case r.output <- append([]byte(nil), buf[:n]...):
				p.inv.Invalidate()
			case <-ioCtx.Done():
				return
			}
		}
		if err != nil {
			readErr = err
			break
		}
	}
	if !errors.Is(readErr, io.EOF) && ioCtx.Err() == nil {
		select {
		case <-s.Done():
		default:
			p.webFailure(r, "终端输出中断："+readErr.Error())
			return
		}
	}
	close(r.output)
	p.inv.Invalidate()
	select {
	case <-ioCtx.Done():
		return
	case <-s.Done():
		r.finished <- s.ExitCode()
		p.inv.Invalidate()
	}
}

func sendTerminal(view *app.WebView, m terminalOutput) {
	data, _ := json.Marshal(m)
	view.PostMessage(string(data))
}

// pump runs on the window thread, including when the terminal page is hidden.
// At most one xterm write is in flight; its ACK is backpressure, not a timer.
func (p *terminalPage) pump(visible bool) {
	select {
	case p.profiles = <-p.profilesDone:
		p.checkingProfiles = false
	default:
	}
	for _, r := range p.runs {
		if r.view != nil {
			p.pumpRun(r, visible && p.active == r)
		}
	}
}

func (p *terminalPage) pumpRun(r *terminalRun, focus bool) {
	select {
	case start := <-r.started:
		if start.err != nil {
			p.fail(r, "无法启动终端："+start.err.Error())
			return
		}
		r.session = start.session
		queueTerminalSize(r, r.size)
		if focus {
			r.focus()
		}
	default:
	}
	if r.awaiting || r.exited {
		return
	}
	if !r.eof {
		select {
		case data, ok := <-r.output:
			if ok {
				r.awaiting = true
				sendTerminal(r.view, terminalOutput{Type: "output", Data: base64.StdEncoding.EncodeToString(data)})
				return
			}
			r.eof = true
		default:
			return
		}
	}
	select {
	case r.code = <-r.finished:
		r.exited = true
		sendTerminal(r.view, terminalOutput{Type: "exit", Code: r.code})
	default:
	}
}

func (p *terminalPage) view(c ui.C) {
	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		gx.ListLogo(c, spec.FeatureTerminal)
		ui.Text(c, "内置终端").Bold().FontSize(c.Theme().Metrics.ScaledText(22))
		if p.environment != nil && ui.Button(c.Key("refresh-profiles"), "刷新入口").Small().Ghost().Disabled(p.checkingProfiles).Clicked() {
			p.checkProfiles()
		}
	})
	if len(p.runs) == 0 {
		ui.Wrap(c, "选工作目录后启动。AI 工具按 Windows 保存的 PATH 打开。").FillWidth().Muted()
	}
	if len(p.runs) < terminalSessionLimit {
		ui.Flow(c).FillWidth().Gap(6).Children(func() {
			for _, profile := range []struct{ id, button, label string }{{"cmd.exe", "打开命令提示符", "命令提示符"}, {"powershell.exe", "打开 PowerShell", "PowerShell"}} {
				if ui.Button(c.Key(profile.id), profile.button).Outline().Disabled(p.picking).Clicked() {
					c.After(func() { p.pick(profile.id, profile.label, nil) })
				}
			}
			for _, profile := range p.profiles {
				if ui.Button(c.Key(profile.id), "打开 "+profile.label).Outline().Disabled(p.picking).Clicked() {
					c.After(func() { p.pick(profile.id, profile.label, nil) })
				}
			}
		})
	} else {
		ui.Text(c, "会话已满，请先关闭一个。").Muted()
	}
	if p.errText != "" {
		ui.Wrap(c, p.errText).FillWidth().Color(c.Theme().Danger)
	}
	if p.picking {
		ui.Text(c, "等待选择工作目录…").Muted()
	}
	if len(p.runs) != 0 {
		ui.Flow(c.Key("sessions")).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			for _, r := range p.runs {
				b := ui.Button(c.Key(r.tabLabel), r.tabLabel).Small().Tooltip(r.dir)
				if r != p.active {
					b = b.Outline()
				}
				if b.Clicked() && r != p.active {
					c.After(func() { p.selectRun(r) })
				}
			}
		})
	}
	if r := p.active; r != nil {
		ui.Flow(c.Key("session-details")).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			if r.errText != "" {
				gx.Badge(c, "会话失败", gx.BadgeDanger)
			} else if r.exited {
				gx.Badge(c, fmt.Sprintf("已退出 · %d", r.code), gx.BadgeNeutral)
			} else if r.session == nil {
				gx.Badge(c, "正在启动", gx.BadgeNeutral)
			} else {
				gx.Badge(c, "运行中", gx.BadgeAccent)
			}
			if ui.Button(c, "关闭会话").Small().Outline().Clicked() {
				c.After(func() { p.close(r) })
			}
		})
		ui.Text(c, r.dir).FillWidth().Mono().Ellipsis().Muted()
		if r.errText != "" {
			ui.Wrap(c, r.errText).FillWidth().Color(c.Theme().Danger)
		}
		if r.view != nil {
			ui.Slot(c).FillWidth().Basis(0).Grow(1).NativeView(r.view.ID())
		}
	}
}
