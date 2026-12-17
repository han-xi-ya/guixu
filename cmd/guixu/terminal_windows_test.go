package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
	"guixu/internal/environment/detect"
)

// The native smoke test drives the real WebView bridge and a real ConPTY shell.
// It needs an interactive Windows desktop with WebView2 installed.
func TestEmbeddedTerminalWebView(t *testing.T) {
	if os.Getenv("GUIXU_TERMINAL_LIVE") == "" {
		t.Skip("requires an interactive desktop and WebView2")
	}
	life, stop := context.WithCancel(t.Context())
	inv := new(app.Invalidator)
	p := newTerminalPage(life, inv, savedTerminalEnvironment)
	defer func() { stop(); p.shutdown() }()
	dir := t.TempDir()
	marker := filepath.Join(dir, "输入验证.txt")
	const text = "中文往返"
	var outcome error
	err := app.RunApplication(func(a *app.Application) error {
		phase := 0
		deadline := time.Now().Add(12 * time.Second)
		var window *app.Window
		var initialSize [2]int
		var tick func()
		tick = func() {
			if time.Now().After(deadline) {
				outcome = fmt.Errorf("terminal live phase %d: %s", phase, p.errText)
				a.Quit()
				return
			}
			if p.errText != "" {
				outcome = fmt.Errorf("%s", p.errText)
				a.Quit()
				return
			}
			if r := p.active; r != nil && r.session != nil {
				switch {
				case phase == 0 && !r.exited:
					phase++
					initialSize = r.size
					if err := window.SetSize(1030, 650); err != nil {
						outcome = err
						a.Quit()
						return
					}
				case phase == 1 && r.size != initialSize:
					phase++
					// Send the same frame as xterm's onData handler through the live bridge.
					input, _ := json.Marshal("[IO.File]::WriteAllText('输入验证.txt','中文往返'); Write-Output 'GUIXU-LIVE-PTY'; exit 23\r")
					r.view.Eval(fmt.Sprintf(`window.viva.postMessage(JSON.stringify({type:'input',data:%s}))`, input))
				case phase == 2 && r.exited:
					phase++
					data, e := os.ReadFile(marker)
					if e != nil || string(data) != text || r.code != 23 {
						outcome = fmt.Errorf("exit=%d, project marker=%q, read error=%v", r.code, data, e)
						a.Quit()
						return
					}
				case phase == 3 && r.size == [2]int{499, 297}:
					a.Quit()
					return
				case phase == 3:
					script := `(() => { const cells = document.querySelector('.xterm-rows'); if (cells && cells.textContent.includes('GUIXU-LIVE-PTY') && document.getElementById('status').textContent.includes('23')) window.viva.postMessage('{"type":"resize","cols":499,"rows":297}'); })()`
					r.view.Eval(script)
				}
			}
			a.PostAfter(40*time.Millisecond, tick)
		}
		p.web.OnReady = func() { a.Post(func() { p.start("powershell.exe", "PowerShell", dir); tick() }) }
		var err error
		window, err = ui.OpenWindow(a, app.Config{Title: "归墟内置终端 验证", Width: 820, Height: 560, Web: &p.web, OnWake: func() { p.pump(true) }, OnClosed: p.cancelRuns}, ui.PageConfig{View: p.view, Invalidator: inv})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != nil {
		t.Fatal(outcome)
	}
}

func TestTerminalProfilesAndTabs(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"git-bash.exe", "cmd/git.exe", "bin/bash.exe", "omp.cmd"} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := newTerminalPage(t.Context(), new(app.Invalidator), func() ([]string, error) {
		return []string{"PATH=" + filepath.Join(root, "cmd") + ";" + root, "PATHEXT=.CMD;.EXE"}, nil
	})
	p.checkProfiles()
	p.profiles = <-p.profilesDone
	p.checkingProfiles = false
	for i := range terminalSessionLimit {
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)
		p.runs = append(p.runs, &terminalRun{ctx: ctx, cancel: cancel, tabLabel: fmt.Sprintf("会话 %d", i+1), dir: fmt.Sprintf(`C:\projects\project-%d`, i+1)})
	}
	first, second := p.runs[0], p.runs[1]
	p.active = first
	s, err := headless.Open(ui.Configure(ui.NewPage(ui.PageConfig{View: p.view, Invalidator: p.inv}), app.Config{Width: 620, Height: 510}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := envFrame{t: t, d: s.Driver()}
	f.see("会话已满")
	f.hide("打开命令提示符")
	f.click("会话 2")
	f.see(second.dir)
	f.click("关闭会话")
	f.see("会话 3")
	if first.ctx.Err() != nil || second.ctx.Err() == nil || p.active == second {
		t.Fatal("关闭标签影响了其他会话或没有取消选中的会话")
	}
	f.see("打开 Git Bash")
	f.see("打开 Oh My Pi")
	f.hide("打开 Claude Code")
	f.hide("打开 Codex")
	f.hide("独立版")
}

func TestEmbeddedTerminalConcurrent(t *testing.T) {
	if os.Getenv("GUIXU_TERMINAL_LIVE") == "" {
		t.Skip("requires an interactive desktop and WebView2")
	}
	life, stop := context.WithCancel(t.Context())
	root := t.TempDir()
	work := filepath.Join(root, "project")
	old := filepath.Join(root, "old dir")
	next := filepath.Join(root, "new dir & test")
	for _, dir := range []string{work, old, next} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{old, next} {
		if err := os.WriteFile(filepath.Join(dir, "omp.cmd"), []byte("@echo off\r\n>selected.txt echo \"%~dp0\"\r\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	base, err := savedTerminalEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	pathValue := "PATH=" + next + ";" + old + ";" + terminalEnv(base, "PATH")
	base = append(slices.DeleteFunc(base, func(entry string) bool { return strings.HasPrefix(strings.ToUpper(entry), "PATH=") }), pathValue)
	p := newTerminalPage(life, new(app.Invalidator), func() ([]string, error) { return base, nil })
	defer func() { stop(); p.shutdown() }()
	var failure error
	var first, second, third *terminalRun
	err = app.RunApplication(func(a *app.Application) error {
		deadline := time.Now().Add(12 * time.Second)
		phase := 0
		abort := func(err error) { failure = err; a.Quit() }
		var tick func()
		tick = func() {
			for _, r := range p.runs {
				if r.errText != "" {
					abort(fmt.Errorf("%s: %s", r.tabLabel, r.errText))
					return
				}
			}
			if time.Now().After(deadline) {
				abort(fmt.Errorf("multi-session phase %d timed out", phase))
				return
			}
			switch {
			case phase == 0 && first.session != nil:
				phase++
				p.start(detect.ToolOmp, "Oh My Pi", work)
				second = p.active
				p.selectRun(first)
			case phase == 1 && second.exited:
				data, err := os.ReadFile(filepath.Join(work, "selected.txt"))
				if err != nil || !strings.EqualFold(filepath.Clean(strings.Trim(strings.TrimSpace(string(data)), `"`)), next) {
					abort(fmt.Errorf("PATH target: %q (%v)", data, err))
					return
				}
				p.start("cmd.exe", "命令提示符", work)
				third = p.active
				phase++
			case phase == 2 && third.session != nil:
				p.close(third)
				p.selectRun(first)
				input, _ := json.Marshal("exit 19\r")
				first.view.Eval(fmt.Sprintf(`window.viva.postMessage(JSON.stringify({type:'input',data:%s}))`, input))
				phase++
			case phase == 3 && first.exited:
				select {
				case <-third.session.Done():
				default:
					a.PostAfter(40*time.Millisecond, tick)
					return
				}
				if first.code != 19 || len(p.runs) != 2 || p.active != first {
					abort(fmt.Errorf("closing a tab changed the remaining sessions"))
					return
				}
				a.Quit()
				return
			}
			a.PostAfter(40*time.Millisecond, tick)
		}
		p.web.OnReady = func() { a.Post(func() { p.start("cmd.exe", "命令提示符", root); first = p.active; tick() }) }
		_, err := ui.OpenWindow(a, app.Config{Title: "归墟终端多会话验证", Class: "GuixuTerminalConcurrentTest", Width: 880, Height: 580, Web: &p.web, OnWake: func() { p.pump(true) }, OnClosed: p.cancelRuns}, ui.PageConfig{View: p.view, Invalidator: p.inv})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if failure != nil {
		t.Fatal(failure)
	}
}

func TestEmbeddedTerminalGitBash(t *testing.T) {
	if os.Getenv("GUIXU_TERMINAL_LIVE") == "" {
		t.Skip("requires Git for Windows")
	}
	env, err := savedTerminalEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := terminalCommandFor(env, gitBashProfile)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	project := t.TempDir()
	run := exec.CommandContext(ctx, cmd.exe, append(cmd.args, "-c", `printf 'git-bash' > .guixu-test-marker`)...)
	run.Dir, run.Env = project, cmd.env
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("Git Bash: %v: %s", err, out)
	}
	if data, err := os.ReadFile(filepath.Join(project, ".guixu-test-marker")); err != nil || string(data) != "git-bash" {
		t.Fatalf("Git Bash did not keep the selected directory: %q %v", data, err)
	}
}
