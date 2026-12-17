package mcpwizard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func errNoHome() error { return errors.New("取不到用户主目录，无法定位客户端配置") }
func errNotDetected(name string) error {
	return fmt.Errorf("未检测到 %s 的配置目录——不凭空创建整棵目录，请手动贴接入片段", name)
}
func errUnknownClient(id string) error { return fmt.Errorf("未建档的客户端：%s", id) }

// ServerSpec 是一枚要写进客户端 mcpServers 的服务条目：键名 + 启动参数。
// 可执行文件路径随每次调用传入（托管软件的落位路径由上层解析，本层不认识具体软件）。
type ServerSpec struct {
	Name string   // mcpServers 里的键名
	Args []string // 启动参数（空 = 无参）
	Env  map[string]string
	// Exact prevents overwriting or removing a differently scoped JSON entry of the same name.
	Exact bool
}

// guixuServer 是归墟自家的条目（历史形状：args=["mcp"]），Attach/Detach 用它。
var guixuServer = ServerSpec{Name: ServerName, Args: []string{"mcp"}}

// serverEntry 是写进 mcpServers 的形状（stdio，绝对路径正斜杠——
// JSON 里反斜杠要转义，正斜杠各家客户端通吃）。
func serverEntry(exe string, sv ServerSpec) map[string]any {
	args := sv.Args
	if args == nil {
		args = []string{}
	}
	entry := map[string]any{"command": filepath.ToSlash(exe), "args": args}
	if len(sv.Env) != 0 {
		entry["env"] = sv.Env
	}
	return entry
}

// attachedIn 判断现有文件里是否已有等价的 sv 条目（command 与 args 都对上才算）。
func attachedIn(format string, data []byte, sv ServerSpec, exe string) bool {
	switch format {
	case fmtJSON:
		var top map[string]json.RawMessage
		if err := json.Unmarshal(stripBOM(data), &top); err != nil {
			return false
		}
		entry, ok := serverOf(top, sv.Name)
		return ok && entryMatches(entry, sv, exe)
	case fmtTOML:
		i := bytes.Index(data, []byte(sentinelStart(sv.Name)))
		j := bytes.Index(data, []byte(sentinelEnd(sv.Name)))
		return i >= 0 && j > i && bytes.Contains(data[i:j], []byte(filepath.ToSlash(exe)))
	}
	return false
}

func serverOf(top map[string]json.RawMessage, name string) (json.RawMessage, bool) {
	var servers map[string]json.RawMessage
	if raw, ok := top["mcpServers"]; ok {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return nil, false
		}
		entry, ok := servers[name]
		return entry, ok
	}
	return nil, false
}

// entryMatches 比对一枚条目的 command 与 args 是否等价于 (exe, sv)。
func entryMatches(raw json.RawMessage, sv ServerSpec, exe string) bool {
	var e struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return false
	}
	if e.Command != filepath.ToSlash(exe) {
		return false
	}
	if sv.Exact && !maps.Equal(e.Env, sv.Env) {
		return false
	}
	return slices.Equal(e.Args, sv.Args) || (len(e.Args) == 0 && len(sv.Args) == 0)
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
// 只增/换 sv 一枚；缩进沿用原档；读不懂就拒写（红线 2）。
func attachJSON(path, exe string, sv ServerSpec) (string, error) {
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
	if old, ok := servers[sv.Name]; ok {
		if entryMatches(old, sv, exe) {
			return "已接入（无变化）", nil
		}
		if sv.Exact {
			return "", fmt.Errorf("已有不同的 %s 登记，未覆盖；请先取消接入或核对原配置", sv.Name)
		}
	}
	entry, err := json.Marshal(serverEntry(exe, sv))
	if err != nil {
		return "", err
	}
	servers[sv.Name] = entry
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

// TOML 哨兵区块：客户端的档是人手维护的，只在各自的哨兵块里动笔。
// guixu 保留历史拼写（无名字段），其余按服务名分块，互不干扰。
func sentinelStart(name string) string {
	if name == ServerName {
		return "# guixu:mcp:start"
	}
	return "# guixu:mcp:" + name + ":start"
}

func sentinelEnd(name string) string {
	if name == ServerName {
		return "# guixu:mcp:end"
	}
	return "# guixu:mcp:" + name + ":end"
}

func tomlBlock(sv ServerSpec, exe string) string {
	args := sv.Args
	if args == nil {
		args = []string{}
	}
	parts := make([]string, 0, len(args))
	for _, a := range args {
		parts = append(parts, `"`+a+`"`)
	}
	return sentinelStart(sv.Name) + "\n[mcp_servers." + sv.Name + "]\ncommand = \"" +
		strings.ReplaceAll(filepath.ToSlash(exe), `\`, `/`) + "\"\nargs = [" +
		strings.Join(parts, ", ") + "]\n" + sentinelEnd(sv.Name) + "\n"
}

func attachTOML(path, exe string, sv ServerSpec) (string, error) {
	var data []byte
	created := true
	if raw, err := os.ReadFile(path); err == nil {
		data, created = raw, false
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("读配置失败：%w", err)
	}
	block := tomlBlock(sv, exe)
	start, end := sentinelStart(sv.Name), sentinelEnd(sv.Name)
	i := bytes.Index(data, []byte(start))
	j := bytes.Index(data, []byte(end))
	if i >= 0 && j > i {
		if bytes.Contains(data[i:j], []byte(filepath.ToSlash(exe))) {
			return "已接入（无变化）", nil
		}
		out := append(append([]byte{}, data[:i]...), append([]byte(block), data[j+len(end):]...)...)
		if err := writeBack(path, out); err != nil {
			return "", err
		}
		return "已接入（哨兵块已更新，原文件已备份）", nil
	}
	if i >= 0 || j >= 0 {
		return "", fmt.Errorf("%s 的 %s 哨兵块残缺（只有单边）——不敢猜，请人工核对", path, sv.Name)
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

// detachJSON 摘掉 mcpServers.<sv.Name> 一枚，其余键（含空 mcpServers 本身）
// 原样保留——那是客户端的地盘，我们只撤自己钉的钉子。
func detachJSON(path string, sv ServerSpec, exe string) (string, error) {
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
		return "", fmt.Errorf("%s 含注释，机器摘除会糟蹋它——请手动删除 %s 条目", path, sv.Name)
	}
	if err := json.Unmarshal(stripBOM(data), &top); err != nil {
		return "", fmt.Errorf("%s 不是可读的 JSON（%v）——拒写", path, err)
	}
	var servers map[string]json.RawMessage
	raw, ok := top["mcpServers"]
	if !ok || json.Unmarshal(raw, &servers) != nil {
		return "本来未接入（无变化）", nil
	}
	old, ok := servers[sv.Name]
	if !ok {
		return "本来未接入（无变化）", nil
	}
	if sv.Exact && !entryMatches(old, sv, exe) {
		return "", fmt.Errorf("现有 %s 登记已变化，未移除", sv.Name)
	}
	delete(servers, sv.Name)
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

// detachTOML 整段摘掉自己那枚服务的哨兵块（含前后空行归位）。
func detachTOML(path string, sv ServerSpec) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "本来未接入（无变化）", nil
	}
	if err != nil {
		return "", fmt.Errorf("读配置失败：%w", err)
	}
	start, end := sentinelStart(sv.Name), sentinelEnd(sv.Name)
	i := bytes.Index(data, []byte(start))
	j := bytes.Index(data, []byte(end))
	if i < 0 && j < 0 {
		return "本来未接入（无变化）", nil
	}
	if i < 0 || j <= i {
		return "", fmt.Errorf("%s 的 %s 哨兵块残缺（只有单边）——不敢猜，请人工核对", path, sv.Name)
	}
	out := append(append([]byte{}, data[:i]...), data[j+len(end):]...)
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

// Attach 把 guixu 写进指定客户端配置，返回上屏话术。
func Attach(id, exe string) (string, error) { return AttachServer(id, guixuServer, exe) }

// Detach 把 guixu 从指定客户端配置里摘干净。
func Detach(id, exe string) (string, error) { return DetachServer(id, guixuServer, exe) }

// AttachServer 把任意一枚 MCP 服务（如托管软件自带的 sculta-mcp）写进指定客户端配置。
// 路径由调用方解析并传入；本层只认客户端建档形状，不认识具体软件（红线 F7）。
func AttachServer(clientID string, sv ServerSpec, exe string) (string, error) {
	home, _ := os.UserHomeDir()
	for _, c := range clientSpecs {
		if c.ID != clientID {
			continue
		}
		dir, path := resolve(c, home, os.Getenv)
		if dir == "" {
			return "", errNoHome()
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return "", errNotDetected(c.Name)
		}
		switch c.Format {
		case fmtJSON:
			return attachJSON(path, exe, sv)
		case fmtTOML:
			return attachTOML(path, exe, sv)
		}
	}
	return "", errUnknownClient(clientID)
}

// DetachServer 把任意一枚 MCP 服务从指定客户端配置里摘干净（别人的条目原样不动）。
func DetachServer(clientID string, sv ServerSpec, exe string) (string, error) {
	home, _ := os.UserHomeDir()
	for _, c := range clientSpecs {
		if c.ID != clientID {
			continue
		}
		dir, path := resolve(c, home, os.Getenv)
		if dir == "" {
			return "", errNoHome()
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			return "", errNotDetected(c.Name)
		}
		switch c.Format {
		case fmtJSON:
			return detachJSON(path, sv, exe)
		case fmtTOML:
			return detachTOML(path, sv)
		}
	}
	return "", errUnknownClient(clientID)
}
