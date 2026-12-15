// servers.go 是"本机 MCP 服务台账"：从已建档客户端的配置文件里扫出**全部**
// 登记过的 mcpServers 条目（不只 guixu 自家）——机主一眼看清这台机器上接了
// 哪些 MCP、各家都登记了什么。严格只读，不写任何文件。
//
// 纪律：
//   - 展示面不是写入源：解析尽力而为，读不懂的档跳过、怪值不影响"名字+command"
//     核心呈现；写路径仍走 attach.go 的外科合并。
//   - env/headers 可能装着密钥：台账只标"含 env"，永不回显值。
package mcpwizard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Server 是台账里的一枚 MCP 服务（同名条目跨客户端合并，登记方列表化）。
type Server struct {
	Name    string
	Command string   // stdio 型的 command（绝对路径或裸命令名）
	Args    string   // args 摘要，仅展示
	URL     string   // 远程型（http/sse）的 url；非空即远程
	HasEnv  bool     // 带 env/headers 字段——可能含密钥，面板只出这个旗标
	Clients []string // 登记它的客户端名
	Found   bool     // command 指向的可执行程序在本机存在（远程型不判）
}

// ScanServers 汇总建档客户端的台账（自家 guixu 置顶，其余按名排序）。
func ScanServers() []Server {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return scanServers(home)
}

// clientServers 扫一档客户端配置里的全部 MCP 条目（单源解析，台账与逐家清单共用）。
// 读不到档/读不懂 = 空表，不报错——展示面尽力而为。
func clientServers(c clientSpec, home string) []rawServer {
	_, path := resolve(c, home, os.Getenv)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	switch c.Format {
	case fmtJSON:
		return parseServersJSON(data)
	case fmtTOML:
		return parseServersTOML(data)
	}
	return nil
}

// ClientServers 一遍扫全部建档客户端，返回"客户端 ID → 它登记的 MCP 条目清单"
// （按名排序）——"每家接了哪些"的正向问法，与台账（按服务列登记方）互为转置，
// 同一份解析口径。设置页逐帧只查这张表，不逐帧读客户端大档。
func ClientServers() map[string][]Server {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	return clientServersAt(home)
}

func clientServersAt(home string) map[string][]Server {
	out := make(map[string][]Server, len(clientSpecs))
	for _, c := range clientSpecs {
		rows := make([]Server, 0, 8)
		for _, r := range clientServers(c, home) {
			rows = append(rows, entryServer(r, []string{c.Name}))
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
		out[c.ID] = rows
	}
	return out
}

func entryServer(r rawServer, clients []string) Server {
	return Server{
		Name: r.Name, Command: r.Command, Args: r.Args, URL: r.URL, HasEnv: r.HasEnv,
		Found:   r.URL == "" && commandFound(r.Command),
		Clients: clients,
	}
}

// scanServers 按给定 home 扫描（测试注入临时 home，不碰真机配置）。
func scanServers(home string) []Server {
	byName := map[string]*Server{}
	for _, c := range clientSpecs {
		for _, r := range clientServers(c, home) {
			s, ok := byName[r.Name]
			if !ok {
				fresh := entryServer(r, nil)
				s = &fresh
				byName[r.Name] = s
			}
			s.Clients = append(s.Clients, c.Name)
		}
	}
	out := make([]Server, 0, len(byName))
	for _, s := range byName {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Name == ServerName) != (out[j].Name == ServerName) {
			return out[i].Name == ServerName
		}
		return out[i].Name < out[j].Name
	})
	return out
}

type rawServer struct {
	Name    string
	Command string
	Args    string
	URL     string
	HasEnv  bool
}

// parseServersJSON 读顶层 mcpServers 对象（与 attach 同一口径：读不懂就整档跳过）。
func parseServersJSON(data []byte) []rawServer {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(stripBOM(data), &top); err != nil {
		return nil
	}
	raw, ok := top["mcpServers"]
	if !ok {
		return nil
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &servers); err != nil {
		return nil
	}
	out := make([]rawServer, 0, len(servers))
	for name, entry := range servers {
		var e struct {
			Command string            `json:"command"`
			URL     string            `json:"url"`
			Args    []json.RawMessage `json:"args"`
			Env     map[string]string `json:"env"`
			Headers map[string]string `json:"headers"`
		}
		if json.Unmarshal(entry, &e) != nil {
			continue
		}
		out = append(out, rawServer{
			Name:    name,
			Command: e.Command,
			Args:    summarizeArgs(e.Args),
			URL:     e.URL,
			HasEnv:  len(e.Env) > 0 || len(e.Headers) > 0,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// summarizeArgs 把 args 折成一行展示文本：字符串项去引号原样拼，非字符串项
// 保留原始 JSON 片段——台账只给人看，不再喂回任何解析器。
func summarizeArgs(args []json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, 0, len(args))
	for _, a := range args {
		var s string
		if json.Unmarshal(a, &s) == nil {
			parts = append(parts, s)
		} else {
			parts = append(parts, string(a))
		}
	}
	return strings.Join(parts, " ")
}

// parseServersTOML 行式尽力扫 [mcp_servers.NAME] 段：只认段头与其下的
// command/url/args/env 键；多行嵌套表等怪形状不追——展示面够用即可。
func parseServersTOML(data []byte) []rawServer {
	var (
		out []rawServer
		cur *rawServer
	)
	flush := func() {
		if cur != nil {
			out = append(out, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "" || strings.HasPrefix(t, "#"):
			continue
		case strings.HasPrefix(t, "["):
			flush()
			rest, ok := strings.CutPrefix(t, "[mcp_servers.")
			if !ok {
				continue
			}
			name := strings.TrimSuffix(rest, "]")
			name = strings.Trim(strings.TrimSpace(name), `"`)
			if name != "" {
				cur = &rawServer{Name: name}
			}
		case cur != nil:
			key, val, ok := strings.Cut(t, "=")
			if !ok {
				continue
			}
			key, val = strings.TrimSpace(key), strings.TrimSpace(val)
			switch key {
			case "command":
				cur.Command = strings.Trim(val, `"'`)
			case "url":
				cur.URL = strings.Trim(val, `"'`)
			case "args":
				a := strings.TrimSuffix(strings.TrimPrefix(val, "["), "]")
				a = strings.ReplaceAll(a, `"`, "")
				cur.Args = strings.Join(strings.Fields(strings.ReplaceAll(a, ",", " ")), " ")
			case "env", "env_vars", "headers":
				cur.HasEnv = true
			}
		}
	}
	flush()
	return out
}

// commandFound 判 command 在本机是否落位：带路径分隔符的直接 stat，裸命令名走 PATH 查找。
func commandFound(cmd string) bool {
	if cmd == "" {
		return false
	}
	if strings.ContainsAny(cmd, `/\`) {
		_, err := os.Stat(filepath.FromSlash(cmd))
		return err == nil
	}
	_, err := exec.LookPath(cmd)
	return err == nil
}
