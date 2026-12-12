package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"guixu/internal/spec"
)

// 逐工具开关（2026-12-12 机主裁定：像 hanxi 那样单独控制，默认全开）：
// <数据根>/state/mcp-access.json 里 {"<键>": false} 关一件；键缺失 = 开。
// 唯一的 fail-closed 例外是 portkill——授权文件损坏/超限/非常规时它按
// "关"处理（普通工具本就是只读或探测，坏了也不该被连坐关掉）。

const (
	toolKeyHosted  = "hosted"  // 托管实况（页面名不在差异面名单里，键名自定）
	toolKeyLogRead = "logread" // 归墟自身日志回读
)

// ToolSwitch 是面板一行：键、展示名、风险档、一句话说明（从 Surface 同源聚合）、当前开关态。
type ToolSwitch struct {
	Key     string
	Name    string
	Risk    string
	Desc    string
	Enabled bool
}

// switchKeys 是七件工具的开关键（portkill 二段算一件），顺序与 Surface 对齐；
// tools 指向 Surface 的注册名，说明文字从那里单源取，面板不再另列一份工具面。
func switchKeys() []struct {
	key, name, risk, desc string
	tools                 []string
} {
	return []struct {
		key, name, risk, desc string
		tools                 []string
	}{
		{toolKeyHosted, "托管实况", "只读", "", []string{"guixu_hosted_status"}},
		{spec.FeatureEnvCheck, "工具链体检", "只读", "", []string{"guixu_envcheck"}},
		{spec.FeatureSysInfo, "软硬件档案", "只读", "", []string{"guixu_sysinfo"}},
		{toolKeyLogRead, "日志回读", "只读", "", []string{"guixu_log_read"}},
		{spec.FeatureLan, "局域网发现", "出网", "", []string{"guixu_lan_scan"}},
		{spec.FeaturePortscan, "端口探测", "出网", "", []string{"guixu_portscan"}},
		// 二段合成一行，Surface 两句拼接太长放不下——这里给短档，双保险细节在面板纪律段。
		{spec.FeaturePortKill, "端口查杀（二段）", "破坏性", "侦察发一次性令牌（120 秒），执行复核三指纹后杀进程", []string{"guixu_portkill_prepare", "guixu_portkill_execute"}},
	}
}

// readAccessDoc 读授权档：reason=="" 为正常；键缺失与"文件不存在"同义。
func readAccessDoc(root string) (map[string]bool, string) {
	path := filepath.Join(root, accessDirName, accessFileName)
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]bool{}, ""
		}
		return nil, fmt.Sprintf("授权文件不可读：%v", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, "授权文件不是常规文件"
	}
	if fi.Size() > maxAccessFileByte {
		return nil, fmt.Sprintf("授权文件超过 %d 字节上限，视为异常", maxAccessFileByte)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Sprintf("授权文件读取失败：%v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Sprintf("授权文件不是合法 JSON 对象：%v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, "授权文件尾部有多余内容，视为损坏"
	}
	doc := map[string]bool{}
	for k, v := range raw {
		known := false
		for _, sk := range switchKeys() {
			if sk.key == k {
				known = true
			}
		}
		if !known {
			return nil, fmt.Sprintf("授权文件含未知键 %q（契约外字段一律不采信）", k)
		}
		var on bool
		if err := json.Unmarshal(v, &on); err != nil {
			return nil, fmt.Sprintf("键 %q 的值不是布尔：%v", k, err)
		}
		doc[k] = on
	}
	return doc, ""
}

// toolEnabled 判一件工具是否放行（键缺失 = 放行）。
func toolEnabled(root, key string) bool {
	doc, reason := readAccessDoc(root)
	if reason != "" {
		return key != spec.FeaturePortKill // 坏档：普通工具照常，portkill 拒
	}
	on, ok := doc[key]
	return !ok || on
}

// ToolSwitches 给面板：七行开关现场，说明从 Surface 单源聚合。
func ToolSwitches(root string) []ToolSwitch {
	doc, reason := readAccessDoc(root)
	surf := make(map[string]string, 8)
	for _, t := range Surface() {
		surf[t.Name] = t.Desc
	}
	out := make([]ToolSwitch, 0, 7)
	for _, k := range switchKeys() {
		enabled := reason == ""
		if enabled {
			v, ok := doc[k.key]
			enabled = !ok || v
		}
		descs := make([]string, 0, len(k.tools))
		for _, tn := range k.tools {
			if d, ok := surf[tn]; ok {
				descs = append(descs, d)
			} else {
				descs = append(descs, tn) // 名字对不上时兜底出注册名，不静默丢行
			}
		}
		desc := k.desc
		if desc == "" {
			desc = strings.Join(descs, "；")
		}
		out = append(out, ToolSwitch{Key: k.key, Name: k.name, Risk: k.risk, Desc: desc, Enabled: enabled})
	}
	return out
}

// SetToolSwitch 写一件开关（读-改-写，别人的键原样保留）。
func SetToolSwitch(root, key string, on bool) error {
	doc, reason := readAccessDoc(root)
	if reason != "" {
		return fmt.Errorf("授权文件坏了，不敢合并写：%s——请人工删除或修好 %s", reason,
			filepath.Join(root, accessDirName, accessFileName))
	}
	known := false
	for _, k := range switchKeys() {
		if k.key == key {
			known = true
		}
	}
	if !known {
		return fmt.Errorf("未登记的开关键：%s", key)
	}
	doc[key] = on
	if err := os.MkdirAll(filepath.Join(root, accessDirName), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(root, accessDirName, accessFileName)
	tmp := path + ".writing"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// accessGuidanceFor 给被关工具的如实指引。
func accessGuidanceFor(root, key string) string {
	return fmt.Sprintf("该工具已被机主在归墟「设置 → AI 接入」关闭（%s 的 %q 键为 false）。"+
		"需要用时让机主在面板打开，或删掉该键（键缺失 = 默认放行）。",
		filepath.Join(root, accessDirName, accessFileName), key)
}

var _ = fs.ErrNotExist
