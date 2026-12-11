package fileshare

// 路径安全：访客给的相对路径必须过三道检查才允许触盘——
// ① filepath.Clean 归一（含反斜杠统一）；② IsLocal 段检查（无 ".."、无冒号、
// 必须 / 开头）；③ Join 之后的根前缀比对（Windows 大小写折叠）。
// 穿越尝试是**拒绝并报错**，不是静默钳位——如实比宽容更安全。

import (
	"errors"
	"path/filepath"
	"strings"
)

// sessionCookieName 会话 Cookie 名：值即 token 本身（HttpOnly，局域网内也防脚本读）。
const sessionCookieName = "gxfs_session"

// errBadPath 路径未通过安全闸（对外统一 400，不回显内部路径）。
var errBadPath = errors.New("非法路径")

// isLocalPath 第二道闸：Clean 后的路径必须是根内的绝对形态。
//
// 检查"段"而不是子串：`a..b` 是合法文件名，`..` 单独成段才是穿越。
// 冒号一律拒绝——Windows 上它既是盘符（C:）也是备用数据流（file:stream）的入口。
func isLocalPath(p string) bool {
	if p == "" || p[0] != '/' {
		return false
	}
	if strings.ContainsRune(p, ':') || strings.ContainsRune(p, 0) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// pathWithin 第三道闸：target 是否落在 root 子树内（含 root 本身）。
// Windows 路径大小写不敏感，前缀比对要折叠；比较双方都已 Clean。
func pathWithin(root, target string) bool {
	r, t := filepath.Clean(root), filepath.Clean(target)
	eq := strings.EqualFold
	if !foldPaths() {
		eq = func(a, b string) bool { return a == b }
	}
	if eq(r, t) {
		return true
	}
	prefix := r + string(filepath.Separator)
	if len(t) < len(prefix) {
		return false
	}
	return eq(t[:len(prefix)], prefix)
}

// resolveIn 把访客相对路径收成 root 内的绝对路径；任何一道闸不过即 errBadPath。
func resolveIn(root, raw string) (string, error) {
	// ① 归一：反斜杠统一成斜杠（Windows 客户端常直接给 E:\x），再 Clean。
	p := filepath.ToSlash(filepath.Clean("/" + strings.ReplaceAll(raw, "\\", "/")))
	// ② IsLocal：段级穿越/盘符/数据流/空字节检查（对 Clean 前后各查一遍，
	//    Clean 前的原始形态才是攻击者真正投递的东西）。
	if !isLocalPath("/"+strings.ReplaceAll(raw, "\\", "/")) || !isLocalPath(p) {
		return "", errBadPath
	}
	// ③ 前缀比对：Join 后再验一次"确在根内"，堵住符号链接以外的所有词法逃逸。
	abs := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(p, "/")))
	if !pathWithin(root, abs) {
		return "", errBadPath
	}
	return abs, nil
}

// ensureDirs 启动前收口两个目录：不存在就创建，存在但非目录就报错。
func ensureDirs(shareDir, inboxDir string) error {
	for _, d := range []string{shareDir, inboxDir} {
		if d == "" {
			continue
		}
		if err := mkdirAll(d); err != nil {
			return err
		}
	}
	return nil
}
