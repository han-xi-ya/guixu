package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestToolSwitchesDefaultOpen(t *testing.T) {
	root := t.TempDir()
	for _, sw := range ToolSwitches(root) {
		if !sw.Enabled {
			t.Fatalf("没建授权文件时 %s 应默认开", sw.Key)
		}
	}
	// 关一件、留其余：写盘后现场读回。
	if err := SetToolSwitch(root, "portscan", false); err != nil {
		t.Fatal(err)
	}
	if toolEnabled(root, "portscan") {
		t.Fatal("关了还放行")
	}
	if !toolEnabled(root, "lan") {
		t.Fatal("别人的键不该被连坐")
	}
	// portkill 显式 false 必须拒。
	if err := SetToolSwitch(root, "portkill", false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := portkillAllowed(root); ok {
		t.Fatal("portkill 关了还放行")
	}
	// 坏档：普通工具照常（默认全开），portkill fail-closed。
	bad := filepath.Join(root, "state", "mcp-access.json")
	if err := os.WriteFile(bad, []byte(`{"portscan": "yes"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !toolEnabled(root, "lan") {
		t.Fatal("坏档不该连坐只读工具")
	}
	if toolEnabled(root, "portkill") {
		t.Fatal("坏档时 portkill 必须拒（fail-closed）")
	}
	// 未知键 = 契约外，拒。
	if err := os.WriteFile(bad, []byte(`{"everything": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, reason := readAccessDoc(root); reason == "" {
		t.Fatal("未知键必须判坏")
	}
}
