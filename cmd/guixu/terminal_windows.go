package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sync"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/standalone"
	"guixu/internal/platform/windows/conpty"
	"guixu/internal/platform/windows/sysdir"
	"guixu/internal/spec"
	"guixu/internal/terminalweb"
	gx "guixu/internal/ui"
)

const terminalAddress = "guixuterm://local/index.html"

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
	life               context.Context
	inv                *app.Invalidator
	web                app.WebHost
	manager            *standalone.Manager
	workers            sync.WaitGroup
	run                *terminalRun
	name, dir, errText string
	picking            bool
}

func newTerminalPage(life context.Context, inv *app.Invalidator, manager *standalone.Manager) *terminalPage {
	return &terminalPage{life: life, inv: inv, manager: manager}
}

func (p *terminalPage) pick(profile, label string, navigate func()) {
	if p.running() {
		p.errText = "已有会话运行。请先关闭当前会话，再打开其他程序。"
		if navigate != nil {
			navigate()
		}
		p.inv.Invalidate()
		return
	}
	if p.picking {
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
				if navigate != nil {
					navigate()
				}
				return
			}
			p.start(profile, label, dir)
			if navigate != nil {
				navigate()
			}
		})
	}()
}

func (p *terminalPage) running() bool { return p.run != nil && !p.run.exited }

func (p *terminalPage) start(profile, label, dir string) {
	if p.running() || p.life.Err() != nil {
		return
	}
	p.close()
	p.name, p.dir, p.errText = label, dir, ""
	ctx, cancel := context.WithCancel(p.life)
	r := &terminalRun{ctx: ctx, cancel: cancel, started: make(chan terminalStart, 1), output: make(chan []byte, 2), input: make(chan string, 32), resize: make(chan [2]int, 1), finished: make(chan uint32, 1)}
	p.run = r
	config := app.WebViewConfig{
		URL:       terminalAddress,
		Scheme:    &app.WebScheme{Name: "guixuterm", Respond: terminalweb.Respond},
		Ephemeral: true, BridgeMainFrameOnly: true,
		Navigate: func(n app.WebNavigation) bool { return n.MainFrame && n.URL == terminalAddress && !r.ready },
		OnMessage: func(text string) {
			if p.run == r {
				p.receive(r, profile, text)
			}
		},
		OnLoad: func(event app.WebLoad) {
			if p.run == r && event.Phase == app.WebLoadFinished && event.Code != app.WebLoadNoError {
				p.webFailure(r, "无法加载终端界面："+event.Description)
			}
		},
		OnProcessFailed: func(app.WebProcessFailure) { p.webFailure(r, "终端界面已停止，终端会话已关闭。") },
	}
	view, err := p.web.Open(config)
	if err != nil {
		p.fail("无法打开内置终端（需要 WebView2 运行时）：" + err.Error())
		return
	}
	if p.run != r {
		view.Close()
		return
	}
	r.view = view
	r.stopLoad = time.AfterFunc(10*time.Second, func() {
		p.inv.Post(func() {
			if p.run == r && !r.ready {
				p.fail("终端界面初始化超时。")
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
		if p.run == r {
			p.fail(message)
		}
	})
}

func (p *terminalPage) close() {
	r := p.run
	if r == nil {
		return
	}
	p.run = nil
	if r.stopLoad != nil {
		r.stopLoad()
	}
	r.cancel()
	if r.view != nil {
		r.view.Close()
	}
	p.inv.Invalidate()
}

// The native window has already disposed the web view; just cancel process I/O.
func (p *terminalPage) cancelRun() {
	if r := p.run; r != nil {
		if r.stopLoad != nil {
			r.stopLoad()
		}
		r.cancel()
	}
}

// shutdown runs after the window loop has stopped, when no more sessions can start.
func (p *terminalPage) shutdown() { p.workers.Wait() }

func (p *terminalPage) fail(message string) { p.close(); p.errText = message; p.inv.Invalidate() }

func (p *terminalPage) startProcess(ctx context.Context, profile, dir string, size [2]int) (*conpty.Session, error) {
	var s *conpty.Session
	start := func(exe string, args, env []string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var err error
		s, err = conpty.Start(exe, dir, args, env, size[0], size[1])
		return err
	}
	var err error
	switch profile {
	case "cmd.exe":
		system, e := sysdir.System()
		if e != nil {
			return nil, e
		}
		err = start(filepath.Join(system, profile), []string{"/d"}, nil)
	case "powershell.exe":
		system, e := sysdir.System()
		if e != nil {
			return nil, e
		}
		err = start(filepath.Join(system, "WindowsPowerShell", "v1.0", profile), []string{"-NoLogo", "-NoProfile"}, nil)
	default:
		err = p.manager.WithLaunchCommand(profile, func(exe string, env []string) error { return start(exe, nil, env) })
	}
	return s, err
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
			dir := p.dir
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
func (p *terminalPage) pump() {
	r := p.run
	if r == nil || r.view == nil {
		return
	}
	select {
	case start := <-r.started:
		if start.err != nil {
			p.fail("无法启动终端：" + start.err.Error())
			return
		}
		r.session = start.session
		queueTerminalSize(r, r.size)
		r.view.Focus()
		sendTerminal(r.view, terminalOutput{Type: "focus"})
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
	})
	if !p.running() {
		ui.Wrap(c, "选定工作目录后启动；从 AI 命令行也可直接打开归墟管理的独立版。").FillWidth().Muted()
		ui.Text(c, "同一时间可打开一个会话。").Muted()
		ui.Flow(c).FillWidth().Gap(6).Children(func() {
			for _, profile := range []struct{ id, button, label string }{{"cmd.exe", "打开命令提示符", "命令提示符"}, {"powershell.exe", "打开 PowerShell", "PowerShell"}} {
				if ui.Button(c.Key(profile.id), profile.button).Outline().Disabled(p.picking).Clicked() {
					c.After(func() { p.pick(profile.id, profile.label, nil) })
				}
			}
			for _, tab := range aiCLITabs {
				if ui.Button(c.Key(tab.id), "打开 "+tab.label+" 独立版").Outline().Disabled(p.picking).Clicked() {
					c.After(func() { p.pick(tab.id, tab.label, nil) })
				}
			}
		})
	}
	if p.errText != "" {
		ui.Wrap(c, p.errText).FillWidth().Color(c.Theme().Danger)
	}
	if p.picking {
		ui.Text(c, "等待选择工作目录…").Muted()
	}
	if r := p.run; r != nil {
		ui.Flow(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, p.name).Bold()
			if r.exited {
				gx.Badge(c, fmt.Sprintf("已退出 · %d", r.code), gx.BadgeNeutral)
			} else if r.session == nil {
				gx.Badge(c, "正在启动", gx.BadgeNeutral)
			} else {
				gx.Badge(c, "运行中", gx.BadgeAccent)
			}
			if ui.Button(c, "关闭会话").Small().Outline().Clicked() {
				c.After(func() { p.close(); p.errText = "" })
			}
		})
		ui.Text(c, p.dir).FillWidth().Mono().Ellipsis().Muted()
		if r.view != nil {
			ui.Slot(c).FillWidth().Basis(0).Grow(1).NativeView(r.view.ID())
		}
	}
}
