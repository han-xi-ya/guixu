package main

// frpc_instances_windows.go —— frpc 多实例运行引擎（hanxi instance 包同谱）：
// 每个项目一个 frpc.exe 子进程；stdout/stderr 逐行进内存环形日志（脱敏 +
// 去 ANSI + 连接状态嗅探）；状态机 stopped→starting→running→(stopped|failed)。
// 归墟不绑 Job Object（hanxi 有），代之以 life 上下文兜底：应用退出即杀全部
// 子进程；页面销毁（切走/关窗）不杀——隧道是机主主动拉起的长活。

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	frpcLogCapacity = 1000
	frpcStopWait    = 10 * time.Second
)

type frpcSnap struct {
	State     string // stopped|starting|running|failed
	Conn      string // idle|connecting|connected|auth_failed|reconnecting|error
	PID       uint32
	Exit      int
	Err       string
	StartedAt time.Time
	StoppedAt time.Time
}

type frpcRun struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	stopping bool
	done     chan struct{}
	lines    []string // 环形（保留最近 frpcLogCapacity 行）
	snap     frpcSnap
}

type frpcManager struct {
	mu    sync.Mutex
	byID  map[string]*frpcRun
	wake  func()
	strip *regexp.Regexp
}

func newFrpcManager(wake func()) *frpcManager {
	return &frpcManager{byID: map[string]*frpcRun{}, wake: wake, strip: regexp.MustCompile(`\x1b\[[0-9;]*m`)}
}

func (m *frpcManager) run(id string) *frpcRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.byID[id]
	if !ok {
		r = &frpcRun{snap: frpcSnap{State: "stopped", Conn: "idle"}}
		m.byID[id] = r
	}
	return r
}

func (m *frpcManager) Snapshot(id string) frpcSnap {
	r := m.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snap
}

func (m *frpcManager) Logs(id string, n int) []string {
	r := m.run(id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) <= n {
		return append([]string(nil), r.lines...)
	}
	return append([]string(nil), r.lines[len(r.lines)-n:]...)
}

func (m *frpcManager) Running(id string) bool {
	s := m.Snapshot(id)
	return s.State == "running" || s.State == "starting"
}

// StopAll 结束全部在途实例（应用退出钩子调用）。
func (m *frpcManager) StopAll() {
	m.mu.Lock()
	runs := make([]*frpcRun, 0, len(m.byID))
	for _, r := range m.byID {
		runs = append(runs, r)
	}
	m.mu.Unlock()
	for _, r := range runs {
		r.mu.Lock()
		if r.cmd != nil && r.cmd.Process != nil {
			r.stopping = true
			_ = r.cmd.Process.Kill()
		}
		r.mu.Unlock()
	}
}

// Start 启动（或幂等跳过）一个项目的实例。exe 必须是归墟托管的落位版本。
func (m *frpcManager) Start(id, exe, cfg string, secrets []string) error {
	r := m.run(id)
	r.mu.Lock()
	if r.cmd != nil {
		r.mu.Unlock()
		return nil // 已在跑：不隐式重启（hanxi 同纪律）
	}
	r.snap = frpcSnap{State: "starting", Conn: "connecting", StartedAt: time.Now()}
	r.done = make(chan struct{})
	r.mu.Unlock()

	cmd := exec.Command(exe, "-c", cfg)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW：输出全归管道
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		var stderr io.Reader
		stderr, err = cmd.StderrPipe()
		if err == nil {
			err = cmd.Start()
			if err == nil {
				r.mu.Lock()
				r.cmd = cmd
				r.snap.PID = uint32(cmd.Process.Pid)
				r.mu.Unlock()
				m.transition(id, "running", "connecting", "")
				go m.pump(r, stdout, secrets)
				go m.pump(r, stderr, secrets)
				go m.wait(r)
				return nil
			}
		}
	}
	r.mu.Lock()
	r.snap.State, r.snap.Conn, r.snap.Err = "failed", "error", "进程启动失败: "+err.Error()
	r.snap.StoppedAt = time.Now()
	r.mu.Unlock()
	m.wake()
	return fmt.Errorf("未能启动客户端：%w", err)
}

// Stop 结束实例并等本代回收（10 秒封顶）。
func (m *frpcManager) Stop(id string) error {
	r := m.run(id)
	r.mu.Lock()
	cmd, done := r.cmd, r.done
	if cmd != nil && cmd.Process != nil {
		r.stopping = true
	}
	r.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Kill(); err != nil {
		return err
	}
	select {
	case <-done:
		return nil
	case <-time.After(frpcStopWait):
		return fmt.Errorf("等待 frpc 进程退出超时")
	}
}

func (m *frpcManager) transition(id, state, conn, msg string) {
	r := m.run(id)
	r.mu.Lock()
	r.snap.State, r.snap.Conn = state, conn
	if msg != "" {
		r.snap.Err = msg
	}
	if state == "running" {
		r.snap.StoppedAt = time.Time{}
	} else if state == "failed" || state == "stopped" {
		if r.snap.StoppedAt.IsZero() {
			r.snap.StoppedAt = time.Now()
		}
	}
	r.mu.Unlock()
	m.wake()
}

func (m *frpcManager) wait(r *frpcRun) {
	err := r.cmd.Wait()
	code := 0
	if err != nil && r.cmd.ProcessState != nil {
		code = r.cmd.ProcessState.ExitCode()
	}
	r.mu.Lock()
	stopping := r.stopping
	r.cmd = nil
	r.snap.PID = 0
	r.snap.Exit = code
	r.snap.StoppedAt = time.Now()
	switch {
	case stopping:
		r.snap.State, r.snap.Conn, r.snap.Err = "stopped", "idle", "已手动停止"
	case code == 0 && r.snap.State == "running":
		r.snap.State, r.snap.Conn, r.snap.Err = "stopped", "idle", ""
	default:
		if r.snap.State != "failed" {
			r.snap.State, r.snap.Conn = "failed", "error"
		}
		r.snap.Err = fmt.Sprintf("frpc 进程异常退出（退出码 %d）", code)
	}
	r.mu.Unlock()
	m.wake()
}

func (m *frpcManager) pump(r *frpcRun, rd io.Reader, secrets []string) {
	br := bufio.NewReader(rd)
	for {
		line, err := br.ReadString('\n')
		if line != "" {
			m.inspect(r, line, secrets)
		}
		if err != nil {
			return
		}
	}
}

// inspect 逐行三件事：连接状态嗅探（关键词表 = hanxi instance.go 同组）、
// 秘密脱敏、环形落账。
func (m *frpcManager) inspect(r *frpcRun, raw string, secrets []string) {
	line := strings.TrimRight(m.strip.ReplaceAllString(raw, ""), "\r\n")
	if line == "" {
		return
	}
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "login to server success") || strings.Contains(lower, "start proxy success") || strings.Contains(lower, "work connection success"):
		m.setConn(r, "connected")
	case strings.Contains(lower, "authorization failed") || strings.Contains(lower, "token is not correct") || strings.Contains(lower, "token is empty") || strings.Contains(lower, "user or token not matched"):
		m.setConn(r, "auth_failed")
	case strings.Contains(lower, "connect to server error") || strings.Contains(lower, "try to reconnect") || strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "connection refused") || strings.Contains(lower, "wait until next retry"):
		m.setConn(r, "reconnecting")
	}
	for _, s := range secrets {
		if s != "" {
			line = strings.ReplaceAll(line, s, "***")
		}
	}
	r.mu.Lock()
	if r.cmd == nil && r.snap.State != "running" {
		r.mu.Unlock()
		return // 本代已回收，迟到的行不再入账
	}
	r.lines = append(r.lines, line)
	if len(r.lines) > frpcLogCapacity {
		r.lines = append(r.lines[:0:0], r.lines[len(r.lines)-frpcLogCapacity:]...)
	}
	r.mu.Unlock()
	m.wake()
}

func (m *frpcManager) setConn(r *frpcRun, conn string) {
	r.mu.Lock()
	if r.snap.State == "running" && r.snap.Conn != conn {
		r.snap.Conn = conn
	}
	r.mu.Unlock()
	m.wake()
}

func exeDir(exe string) string {
	if i := strings.LastIndexAny(exe, `\/`); i > 0 {
		return exe[:i]
	}
	return "."
}
