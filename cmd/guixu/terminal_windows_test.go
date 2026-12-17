package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// The native smoke test drives the real WebView bridge and a real ConPTY shell.
// It needs an interactive Windows desktop with WebView2 installed.
func TestEmbeddedTerminalWebView(t *testing.T) {
	if os.Getenv("GUIXU_TERMINAL_LIVE") == "" {
		t.Skip("requires an interactive desktop and WebView2")
	}
	life, stop := context.WithCancel(t.Context())
	inv := new(app.Invalidator)
	p := newTerminalPage(life, inv, nil)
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
			if r := p.run; r != nil && r.session != nil {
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
		window, err = ui.OpenWindow(a, app.Config{Title: "归墟内置终端 验证", Width: 820, Height: 560, Web: &p.web, OnWake: p.pump, OnClosed: p.cancelRun}, ui.PageConfig{View: p.view, Invalidator: inv})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if outcome != nil {
		t.Fatal(outcome)
	}
}
