// repoint.go 是"MCP 登记的自动改指"：托管软件升级/切生效版后，把各客户端
// mcpServers 里指向 `<versions>/<id>/<旧版>/…` 的 command/args 路径改指生效版
// 目录（版本段之后的相对路径原样保留）。与桌面 .lnk 跟链（desktoplink.Repoint）
// 同一纪律：只动落在自家版本目录前缀下的路径，别家条目、裸命令名、远程型
// url 一概不碰。
//
// 写回是字节级替换（不是重排 JSON/TOML）：先解码找出该改的字符串，再把
// 原文里对应的引号字面量整串换掉——注释、键序、缩进、别人的字段全部原样。
// 含注释/读不懂的 JSON 档跳过不改（fail-closed，台账"程序缺失"旗标兜底）。
package mcpwizard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Repointed 是一枚被改写的登记条目（供调用方回话上屏/打日志）。
type Repointed struct {
	Client string // 客户端展示名
	Server string // mcpServers 里的键名
	From   string // 旧路径原文
	To     string // 新路径（沿用旧值的斜杠风格）
}

// RepointVersions 扫全部建档客户端配置，把 idPrefix（<root>/versions/<id>）
// 之下、版本段不等于生效版的落位路径改指 activePrefix（<root>/versions/<id>/<生效版>）。
// 返回实际改写的条目；单个客户端读不到/写不进只跳过自己，不影响其余。
func RepointVersions(idPrefix, activePrefix string) []Repointed {
	home, _ := os.UserHomeDir()
	if home == "" || idPrefix == "" || activePrefix == "" {
		return nil
	}
	var out []Repointed
	for _, c := range clientSpecs {
		dir, path := resolve(c, home, os.Getenv)
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		switch c.Format {
		case fmtJSON:
			out = append(out, repointJSON(c.Name, path, data, idPrefix, activePrefix)...)
		case fmtTOML:
			out = append(out, repointTOML(c.Name, path, data, idPrefix, activePrefix)...)
		}
	}
	return out
}

// repointPath 判一个字符串值是否落在 idPrefix 下的**非生效版**目录里，
// 是则返回改指后的新值（保持原值的 / 与 \ 风格）。
func repointPath(v, idPrefix, activePrefix string) (string, bool) {
	if v == "" {
		return v, false
	}
	n := filepath.ToSlash(v)
	p := filepath.ToSlash(idPrefix)
	if !strings.HasPrefix(strings.ToLower(n), strings.ToLower(p)+"/") {
		return v, false
	}
	rest := n[len(p)+1:]
	seg, tail, has := strings.Cut(rest, "/")
	if !has { // 指到版本目录本身而不是里面的文件：不是我们的登记形状，不动
		return v, false
	}
	want := filepath.ToSlash(activePrefix)
	if strings.EqualFold(seg, filepath.Base(want)) {
		return v, false // 已经指生效版
	}
	nn := want + "/" + tail
	if !strings.Contains(n, "/") || strings.Contains(v, `\`) {
		nn = strings.ReplaceAll(nn, "/", `\`)
	}
	return nn, true
}

// repointJSON 解码找目标串，再对原文做引号字面量的字节级替换。
func repointJSON(client, path string, data []byte, idPrefix, activePrefix string) []Repointed {
	var top map[string]json.RawMessage
	if json.Unmarshal(stripBOM(data), &top) != nil {
		return nil
	}
	raw, ok := top["mcpServers"]
	if !ok {
		return nil
	}
	var servers map[string]json.RawMessage
	if json.Unmarshal(raw, &servers) != nil {
		return nil
	}
	type repl struct{ from, to string }
	var reps []repl
	var out []Repointed
	for _, name := range sortedKeys(servers) {
		var e struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
		}
		if json.Unmarshal(servers[name], &e) != nil {
			continue
		}
		record := func(from, to string) {
			reps = append(reps, repl{from, to})
			for _, r := range out {
				if r.Client == client && r.Server == name {
					return
				}
			}
			out = append(out, Repointed{Client: client, Server: name, From: from, To: to})
		}
		if nv, ch := repointPath(e.Command, idPrefix, activePrefix); ch {
			record(e.Command, nv)
		}
		for _, a := range e.Args {
			if nv, ch := repointPath(a, idPrefix, activePrefix); ch {
				record(a, nv)
			}
		}
	}
	if len(reps) == 0 {
		return nil
	}
	next := data
	for _, r := range reps {
		qf, err1 := json.Marshal(r.from)
		qt, err2 := json.Marshal(r.to)
		if err1 != nil || err2 != nil {
			continue
		}
		next = bytes.ReplaceAll(next, qf, qt)
	}
	if bytes.Equal(next, data) {
		return nil // 解码了但原文对不上（如 \u 转义写法）：不动，交人工
	}
	if err := writeBack(path, next); err != nil {
		return nil
	}
	return out
}

// repointTOML 只在 [mcp_servers.NAME] 段内改 command/args 行的引号串，
// 行首键名、缩进、段外内容原样。
func repointTOML(client, path string, data []byte, idPrefix, activePrefix string) []Repointed {
	text := string(data)
	var (
		out     []Repointed
		curName string
		changed bool
	)
	lines := strings.Split(text, "\n")
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "[") {
			rest, ok := strings.CutPrefix(t, "[mcp_servers.")
			if !ok {
				curName = ""
				continue
			}
			curName = strings.Trim(strings.TrimSpace(strings.TrimSuffix(rest, "]")), `"`)
			continue
		}
		if curName == "" {
			continue
		}
		key := strings.TrimSpace(strings.SplitN(t, "=", 2)[0])
		if key != "command" && key != "args" {
			continue
		}
		eq := strings.Index(ln, "=")
		if eq < 0 {
			continue
		}
		head, tail := ln[:eq+1], ln[eq+1:]
		nt, pairs, ch := repointQuoted(tail, idPrefix, activePrefix)
		if !ch {
			continue
		}
		lines[i] = head + nt
		changed = true
		seen := false
		for _, r := range out {
			if r.Server == curName {
				seen = true
				break
			}
		}
		if !seen && len(pairs) > 0 {
			out = append(out, Repointed{Client: client, Server: curName, From: pairs[0][0], To: pairs[0][1]})
		}
	}
	if !changed {
		return nil
	}
	if err := writeBack(path, []byte(strings.Join(lines, "\n"))); err != nil {
		return nil
	}
	return out
}

// repointQuoted 把一行里所有落在旧版目录下的引号串换掉（TOML 的 command 值
// 与 args 数组元素共用），并逐串回传 from→to。
func repointQuoted(s, idPrefix, activePrefix string) (string, [][2]string, bool) {
	var b strings.Builder
	var pairs [][2]string
	for {
		i := strings.IndexByte(s, '"')
		if i < 0 {
			b.WriteString(s)
			return b.String(), pairs, len(pairs) > 0
		}
		j := strings.IndexByte(s[i+1:], '"')
		if j < 0 {
			b.WriteString(s)
			return b.String(), pairs, len(pairs) > 0
		}
		q := s[i+1 : i+1+j]
		// TOML 基本串里的 \\ 是转义反斜杠：判定时还原，写回时再转义回去。
		plain := strings.ReplaceAll(q, `\\`, `\`)
		nv, ch := repointPath(plain, idPrefix, activePrefix)
		b.WriteString(s[:i+1])
		if ch {
			esc := strings.ReplaceAll(nv, `\`, `\\`)
			b.WriteString(esc)
			pairs = append(pairs, [2]string{plain, nv})
		} else {
			b.WriteString(q)
		}
		s = s[i+1+j:]
	}
}

// sortedKeys 给 JSON 条目一个稳定遍历序（报告按名排序，跨运行可复现）。
func sortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
