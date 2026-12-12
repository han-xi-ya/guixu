package mcpwizard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func errNoHome() error { return errors.New("取不到用户主目录，无法定位客户端配置") }
func errNotDetected(name string) error {
	return fmt.Errorf("未检测到 %s 的配置目录——不凭空创建整棵目录，请手动贴接入片段", name)
}
func errUnknownClient(id string) error { return fmt.Errorf("未建档的客户端：%s", id) }

// serverEntry 是写进 mcpServers 的形状（stdio，绝对路径正斜杠——
// JSON 里反斜杠要转义，正斜杠各家客户端通吃）。
func serverEntry(exe string) map[string]any {
	return map[string]any{"command": filepath.ToSlash(exe), "args": []string{"mcp"}}
}

// attachedIn 判断现有文件里是否已有指向该 exe 的 guixu 条目。
func attachedIn(format string, data []byte, exe string) bool {
	want := filepath.ToSlash(exe)
	switch format {
	case fmtJSON:
		var top map[string]json.RawMessage
		if err := json.Unmarshal(stripBOM(data), &top); err != nil {
			return false
		}
		entry, ok := serverOf(top)
		return ok && entryCommand(entry) == want
	case fmtTOML:
		i := bytes.Index(data, []byte(tomlSentinelStart))
		j := bytes.Index(data, []byte(tomlSentinelEnd))
		return i >= 0 && j > i && bytes.Contains(data[i:j], []byte(want))
	}
	return false
}

func serverOf(top map[string]json.RawMessage) (json.RawMessage, bool) {
	var servers map[string]json.RawMessage
	if raw, ok := top["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return nil, false
		}
		entry, ok := servers[ServerName]
		return entry, ok
	}
	return nil, false
}

func entryCommand(raw json.RawMessage) string {
	var e struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return ""
	}
	return e.Command
}

func stripBOM(data []byte) []byte { return bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) }

// attachJSON 是外科合并：顶层键与 mcpServers 里别人的条目原样保留，
// 只增/换 guixu 一枚；缩进沿用原档；读不懂就拒写（红线 2）。
func attachJSON(path, exe string) (string, error) {
	var top map[string]json.RawMessage
	indent := "  "
	bom := false
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		top = map[string]json.RawMessage{}
	case err != nil:
		return "", fmt.Errorf("读配置失败：%w", err)
	default:
		bom = !bytes.Equal(data, stripBOM(data))
		if strings.HasPrefix(strings.TrimSpace(string(data)), "//") || jsonHasComments(data) {
			return "", fmt.Errorf("%s 含注释，机器合并会糟蹋它——请用面板里的手动片段", path)
		}
		if err := json.Unmarshal(stripBOM(data), &top); err != nil {
			return "", fmt.Errorf("%s 不是可读的 JSON（%v）——拒写，请手动贴片段", path, err)
		}
		indent = detectIndent(stripBOM(data))
	}
	var servers map[string]json.RawMessage
	if raw, ok := top["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return "", fmt.Errorf("%s 的 mcpServers 不是对象——不敢动，请人工核对", path)
		}
	} else {
		servers = map[string]json.RawMessage{}
	}
	if old, ok := servers[ServerName]; ok && entryCommand(old) == filepath.ToSlash(exe) {
		return "已接入（无变化）", nil
	}
	entry, err := json.Marshal(serverEntry(exe))
	if err != nil {
		return "", err
	}
	servers[ServerName] = entry
	rawServers, err := json.MarshalIndent(servers, "", indent)
	if err != nil {
		return "", err
	}
	top["mcpServers"] = rawServers
	out, err := json.MarshalIndent(top, "", indent)
	if err != nil {
		return "", err
	}
	out = append(out, '\n')
	if bom {
		out = append([]byte{0xEF, 0xBB, 0xBF}, out...)
	}
	created := !fileExists(path)
	if err := writeBack(path, out); err != nil {
		return "", err
	}
	if created {
		return "已接入（新建配置文件）", nil
	}
	return "已接入（原文件已备份为 " + backupExt + "）", nil
}

// fileExists 独立成函数：os.Stat 的两态判断在两个 attach 路径里都要用。
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// jsonHasComments 粗检 /* */ 与行首 //（在字符串外才算——这里用保守启发式：
// 出现即拒写，误杀只是退回手动片段，不会写坏别人的档）。
func jsonHasComments(data []byte) bool {
	return bytes.Contains(data, []byte("/*")) || bytes.Contains(data, []byte("\n//")) || bytes.Contains(data, []byte("{\n//"))
}

// detectIndent 沿用原档首层缩进；认不出来用两空格。
func detectIndent(data []byte) string {
	for _, line := range bytes.Split(data, []byte("\n")) {
		t := bytes.TrimLeft(line, " \t")
		if len(t) == len(line) || len(t) == 0 {
			continue
		}
		ws := line[:len(line)-len(t)]
		if bytes.Contains(ws, []byte("\t")) {
			return "\t"
		}
		return string(ws)
	}
	return "  "
}

// writeBack 备份 + 临时文件原子替换。
func writeBack(path string, out []byte) error {
	if fileExists(path) {
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("备份前读取失败：%w", err)
		}
		if err := os.WriteFile(path+backupExt, data, 0o600); err != nil {
			return fmt.Errorf("写备份失败：%w", err)
		}
	}
	tmp := path + ".guixu-writing"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return fmt.Errorf("写临时文件失败：%w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("配置落位失败：%w", err)
	}
	return nil
}

// TOML 哨兵区块：Codex 的档是人手维护的，只在自己的哨兵块里动笔。
const (
	tomlSentinelStart = "# guixu:mcp:start"
	tomlSentinelEnd   = "# guixu:mcp:end"
)

func attachTOML(path, exe string) (string, error) {
	var data []byte
	created := true
	if raw, err := os.ReadFile(path); err == nil {
		data, created = raw, false
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("读配置失败：%w", err)
	}
	want := filepath.ToSlash(exe)
	// 区块里的路径也统一正斜杠（TOML 字面量串不转义，正斜杠免歧义）。
	block := tomlSentinelStart + "\n[mcp_servers." + ServerName + "]\ncommand = \"" +
		strings.ReplaceAll(want, `\`, `/`) + "\"\nargs = [\"mcp\"]\n" + tomlSentinelEnd + "\n"
	i := bytes.Index(data, []byte(tomlSentinelStart))
	j := bytes.Index(data, []byte(tomlSentinelEnd))
	if i >= 0 && j > i {
		if bytes.Contains(data[i:j], []byte(want)) {
			return "已接入（无变化）", nil
		}
		out := append(append([]byte{}, data[:i]...), append([]byte(block), data[j+len(tomlSentinelEnd):]...)...)
		if err := writeBack(path, out); err != nil {
			return "", err
		}
		return "已接入（哨兵块已更新，原文件已备份）", nil
	}
	if i >= 0 || j >= 0 {
		return "", fmt.Errorf("%s 的 guixu 哨兵块残缺（只有单边）——不敢猜，请人工核对", path)
	}
	out := data
	if len(out) > 0 && !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, '\n')
	}
	out = append(out, []byte("\n"+block)...)
	if err := writeBack(path, out); err != nil {
		return "", err
	}
	if created {
		return "已接入（新建配置文件）", nil
	}
	return "已接入（追加哨兵块，原文件已备份）", nil
}

// detachJSON 摘掉 mcpServers.guixu 一枚，其余键（含空 mcpServers 本身）
// 原样保留——那是客户端的地盘，我们只撤自己钉的钉子。
func detachJSON(path, exe string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "本来未接入（无变化）", nil
	}
	if err != nil {
		return "", fmt.Errorf("读配置失败：%w", err)
	}
	bom := !bytes.Equal(data, stripBOM(data))
	var top map[string]json.RawMessage
	if jsonHasComments(data) {
		return "", fmt.Errorf("%s 含注释，机器摘除会糟蹋它——请手动删除 guixu 条目", path)
	}
	if err := json.Unmarshal(stripBOM(data), &top); err != nil {
		return "", fmt.Errorf("%s 不是可读的 JSON（%v）——拒写", path, err)
	}
	var servers map[string]json.RawMessage
	raw, ok := top["mcpServers"]
	if !ok || json.Unmarshal(raw, &servers) != nil {
		return "本来未接入（无变化）", nil
	}
	old, ok := servers[ServerName]
	if !ok {
		return "本来未接入（无变化）", nil
	}
	_ = old
	delete(servers, ServerName)
	rawServers, err := json.MarshalIndent(servers, "", detectIndent(stripBOM(data)))
	if err != nil {
		return "", err
	}
	top["mcpServers"] = rawServers
	out, err := json.MarshalIndent(top, "", detectIndent(stripBOM(data)))
	if err != nil {
		return "", err
	}
	out = append(out, '\n')
	if bom {
		out = append([]byte{0xEF, 0xBB, 0xBF}, out...)
	}
	if err := writeBack(path, out); err != nil {
		return "", err
	}
	return "已取消接入（原文件已备份）", nil
}

// detachTOML 整段摘掉自己的哨兵块（含前后空行归位）。
func detachTOML(path, exe string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "本来未接入（无变化）", nil
	}
	if err != nil {
		return "", fmt.Errorf("读配置失败：%w", err)
	}
	i := bytes.Index(data, []byte(tomlSentinelStart))
	j := bytes.Index(data, []byte(tomlSentinelEnd))
	if i < 0 && j < 0 {
		return "本来未接入（无变化）", nil
	}
	if i < 0 || j <= i {
		return "", fmt.Errorf("%s 的 guixu 哨兵块残缺（只有单边）——不敢猜，请人工核对", path)
	}
	out := append(append([]byte{}, data[:i]...), data[j+len(tomlSentinelEnd):]...)
	out = bytes.TrimLeft(out, "\n")
	if len(data[:i]) > 0 {
		head := bytes.TrimRight(data[:i], "\n")
		out = append(append(head, '\n', '\n'), out...)
	}
	if err := writeBack(path, out); err != nil {
		return "", err
	}
	return "已取消接入（哨兵块已摘除，原文件已备份）", nil
}
