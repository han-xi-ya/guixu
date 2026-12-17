package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

func TestMottyScopedAttachFollowsVersion(t *testing.T) {
	// Use the installed upstream binary against an isolated, sanitized profile
	// when requested; otherwise serve the MCP contract in a child test process.
	upstream := os.Getenv("GUIXU_TEST_MOTTY_EXE")
	root, agent := t.TempDir(), t.TempDir()
	t.Setenv("GUIXU_DATA_ROOT", root)
	t.Setenv("PI_CODING_AGENT_DIR", agent)
	s, _ := spec.Get("motty")
	book := ledger.NewOwnLedger(root)
	oldVersion, newVersion := "0.4.87", "0.4.88"
	for _, v := range []string{oldVersion, newVersion} {
		dir := dataroot.VersionDirIn(root, s.ID, v)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		source := upstream
		if v == newVersion && os.Getenv("GUIXU_TEST_MOTTY_EXE_2") != "" {
			source = os.Getenv("GUIXU_TEST_MOTTY_EXE_2")
		}
		if source == "" {
			var err error
			source, err = os.Executable()
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := engine.CopyFile(source, filepath.Join(dir, s.Process.Exe)); err != nil {
			t.Fatal(err)
		}
		book.RecordInstall(s.ID, v, ledger.TakeoverRecord{})
	}
	if upstream != "" {
		fixture := os.Getenv("GUIXU_TEST_MOTTY_PROFILE")
		if fixture == "" {
			t.Fatal("real executable requires a synthetic profile")
		}
		dir := filepath.Join(dataroot.VersionDirIn(root, s.ID, oldVersion), s.Quirks.SharedProfile)
		if err := engine.CopyTree(fixture, dir); err != nil {
			t.Fatal(err)
		}
	} else {
		mode := *s.MCP
		mode.Args = []string{"-test.run=^TestMottyScopedMCPChild$", "--", "mcp-serve"}
		s.MCP = &mode
	}
	if err := book.SetActive(s.ID, oldVersion, "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := book.Write(root); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(agent, "mcp.json")
	if err := os.WriteFile(config, []byte(`{"mcpServers":{"unrelated":{"command":"do-not-touch","args":["sample"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	inv := new(app.Invalidator)
	panel := scopedMCPControls(s, inv)
	p := vivaui.NewPage(vivaui.PageConfig{Invalidator: inv, View: func(c vivaui.C) { vivaui.Column(c).Fill().Children(func() { panel(c) }) }})
	ss, err := headless.Open(vivaui.Configure(p, app.Config{Width: 660, Height: 500}), nil, headless.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	click := func(label string) {
		t.Helper()
		if err := ss.ClickLabel(label); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(text string) {
		t.Helper()
		if err := ss.WaitFor(func(app.Snapshot) bool { return ss.HasText(text) }, 7*time.Second); err != nil {
			t.Fatalf("want %s: %v, view %v", text, err, ss.Texts())
		}
	}
	click("读取已授权主机")
	expect("Loopback fixture")
	click("接入 OMP")
	expect("已接入：Loopback fixture")
	type entryConfig struct {
		Command string
		Args    []string
		Env     map[string]string
	}
	read := func() map[string]entryConfig {
		t.Helper()
		var file struct{ MCPServers map[string]entryConfig }
		data, err := os.ReadFile(config)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &file); err != nil {
			t.Fatal(err)
		}
		if file.MCPServers["unrelated"].Command != "do-not-touch" {
			t.Fatal("unrelated MCP changed")
		}
		return file.MCPServers
	}
	for _, v := range []string{oldVersion, newVersion, oldVersion} {
		if err := engine.SelectLocalVersion(root, s.ID, v); err != nil {
			t.Fatal(err)
		}
		repointHostedMCPAt(root, s.ID)
		entry, ok := read()[s.MCP.Name]
		want := filepath.ToSlash(filepath.Join(dataroot.VersionDirIn(root, s.ID, v), s.Process.Exe))
		if !ok || entry.Command != want || !slices.Equal(entry.Args, scopedServer(s, scopedHost{id: "host_fixture"}).Args) || len(entry.Env) != 1 {
			t.Fatalf("incorrect scoped config at %s: %+v", v, entry)
		}
		hosts, err := runScopedCatalog(entry.Command, s.MCP.UnsetProfileEnv, entry.Args)
		if err != nil || len(hosts) != 1 || hosts[0].id != "host_fixture" {
			t.Fatalf("version %s: hosts=%v, %v", v, hosts, err)
		}
	}
	click("取消接入")
	if _, ok := read()[s.MCP.Name]; ok {
		t.Fatal("scoped MCP was not removed")
	}
	if _, err := os.Stat(config + ".guixu-bak"); err != nil {
		t.Fatal(err)
	}
}

func TestMottyScopedMCPChild(t *testing.T) {
	if !slices.Contains(os.Args, "mcp-serve") {
		return
	}
	if err := serveFixtureHosts(os.Stdin, os.Stdout); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func serveFixtureHosts(in io.Reader, out io.Writer) error {
	decoder, encoder := json.NewDecoder(in), json.NewEncoder(out)
	for {
		var r struct {
			ID     json.RawMessage
			Method string
		}
		if err := decoder.Decode(&r); err != nil {
			return err
		}
		var result any
		switch r.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{}, "serverInfo": map[string]string{"name": "fixture", "version": "1"}}
		case "tools/call":
			result = map[string]any{"content": []map[string]string{{"type": "text", "text": strings.TrimSpace(`host_fixture: Loopback fixture fixture@127.0.0.1:22`)}}}
		default:
			continue
		}
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": r.ID, "result": result}); err != nil {
			return err
		}
	}
}
