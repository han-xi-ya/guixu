// Package ledger 是归墟自己的账：账本（own.go）、偏好（prefs.go）、备份与体量。
//
// ledger.go 只留路径解析工具 —— 账本读写的纪律都写在 own.go。
package ledger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveRoot 展开环境变量并返回绝对路径。
//
// **Windows 用的是 %VAR% 而不是 $VAR** —— os.ExpandEnv 只认后一种，
// 所以这里两种都换（红线 D5：判据要按目标的真实约定来，不是按库的默认行为）。
func ResolveRoot(root string) (string, error) {
	expanded := expandWindowsEnv(root)
	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("解析路径 %q 失败: %w", expanded, err)
	}
	return abs, nil
}

// expandWindowsEnv 展开 %VAR% 与 $VAR 两种写法。
func expandWindowsEnv(s string) string {
	if strings.Contains(s, "%") {
		s = expandPercentEnv(s)
	}
	return os.ExpandEnv(s)
}

// expandPercentEnv 展开 %NAME%，未定义的环境变量原样保留（不换成空串 ——
// 换空会让路径悄悄指到当前目录，比报错更坏）。
func expandPercentEnv(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '%' {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		name := s[i+1 : i+1+j]
		if name == "" {
			// "%%" 视作字面 %
			b.WriteByte('%')
			i += 2
			continue
		}
		if v, ok := os.LookupEnv(name); ok {
			b.WriteString(v)
		} else {
			b.WriteString(s[i : i+j+2])
		}
		i += j + 2
	}
	return b.String()
}
