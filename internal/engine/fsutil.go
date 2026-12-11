package engine

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"guixu/internal/ledger"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
)

// 本文件是引擎的**文件系统共用件**（装、目录位、以及迁移工具都用同一份口径）。
//
// 为什么单列一处：落位这件事有好几个消费者（装机复核、目录位回答落位、
// 一次性迁移、判据 own-layout）。每个消费者各自写一遍"怎么数文件、
// 怎么算锚点"，就会出现"同一目录一处说装了另一处说没装"的账实分歧 ——
// 那正是旧实现与 旧实现现场留下残骸的成因（红线 B5/F7 同族）。

// AlreadyThereError 说"归墟里已经有这一版了"。
//
// 装机与迁移共用它：**不覆盖**是落位树的规矩，不是某一家的脾气。
type AlreadyThereError struct {
	Path string
}

func (e *AlreadyThereError) Error() string {
	return fmt.Sprintf("归墟里已经有这一版（%s）—— 归墟**不覆盖**已有落位，"+
		"要换请先撤下再装，或换一个版本号", e.Path)
}

// AnchorPath 在版本目录里定位锚点文件（根目录或**单层**包装目录）。
//
// 口径照实测：旧管家的落位允许"根目录或单层包装目录"两种形状，不是恒在根。
// spec.Layout.AnchorAtRoot=true 时**只认根**。
//
// 找不到锚点 = 这一份不是可运行落位，装与迁移都必须拒绝：
// 放进去一个没有 exe 的目录，界面上就是一家"装了但起不来"的软件（红线 A2）。
func AnchorPath(dir string, s spec.Spec) (string, error) {
	outer, err := layoutAnchor(dir, s)
	if err != nil || s.Layout.PreferredExeDir == "" {
		return outer, err
	}
	sub := s.Layout.PreferredExeDir
	if !safeVersion(sub) {
		return "", fmt.Errorf("不安全的程序子目录 %q", sub)
	}
	inner := filepath.Join(filepath.Dir(outer), sub, filepath.Base(outer))
	if err := layoutFile(dir, inner); err != nil {
		if os.IsNotExist(err) {
			return outer, nil // 老版本只有外层程序。
		}
		return "", err
	}
	return inner, nil
}

func layoutAnchor(dir string, s spec.Spec) (string, error) {
	if s.Layout.Anchor == "" {
		return "", fmt.Errorf("spec %q 没声明落位锚点，无法确认这一家搬进来算不算成功", s.ID)
	}
	root, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !root.IsDir() || !pathinfo.Plain(root) {
		return "", fmt.Errorf("落位根 %s 不是普通目录", dir)
	}
	for _, rel := range s.Layout.Required {
		if err := layoutFile(dir, rel); err != nil {
			return "", fmt.Errorf("必需文件 %q 不符合落位约定: %w", rel, err)
		}
	}
	if err := layoutFile(dir, s.Layout.Anchor); err == nil {
		return filepath.Clean(s.Layout.Anchor), nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("锚点 %q: %w", s.Layout.Anchor, err)
	}
	if s.Layout.AnchorAtRoot {
		return "", fmt.Errorf("锚点 %s 不在 %s 的根目录（这家声明了必须在根）", s.Layout.Anchor, dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("读版本目录失败: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		rel := filepath.Join(e.Name(), s.Layout.Anchor)
		if err := layoutFile(dir, rel); err == nil {
			return rel, nil
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("锚点 %q: %w", rel, err)
		}
	}
	return "", fmt.Errorf("%s 里找不到锚点 %s（根目录与单层包装目录都翻过了）—— 这一份不是可运行落位",
		dir, s.Layout.Anchor)
}

// 不先 Clean：每一级都必须是根内的真实条目，不能跨过 .. 或重解析点。
func layoutFile(dir, rel string) error {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if !filepath.IsLocal(part) || part == "." || strings.TrimRight(part, ". ") != part ||
			strings.ContainsAny(part, `\:*?"<>|`) {
			return fmt.Errorf("不安全的相对路径 %q", rel)
		}
	}
	for i, part := range parts {
		dir = filepath.Join(dir, part)
		st, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !pathinfo.Plain(st) || (i < len(parts)-1 && !st.IsDir()) ||
			(i == len(parts)-1 && !st.Mode().IsRegular()) {
			return fmt.Errorf("%s 非普通文件路径（可能是目录、链接或重解析点）", dir)
		}
	}
	return nil
}

// CountTree 数目录里的普通文件数与总字节数。
//
// 复核口径就是这一份（装机、迁移、判据都调它）—— 两处算法不同，
// "字节数对得上"这句话就没有意义。
func CountTree(dir string) (files int, bytes int64, err error) {
	err = filepath.Walk(dir, func(p string, info os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if info.IsDir() {
			return nil
		}
		if info.Mode().IsRegular() {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return files, bytes, err
}

// NonEmptyDir 判断目录存在且**里面有东西**。
//
// "有目录但空着"必须算没有（实测旧实现侧就有两枚装失败留下的空版本目录）。
func NonEmptyDir(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return false
	}
	return true
}

// HumanBytes 把字节数说成人话（界面与命令行共用一份）。
//
// 实现只有一份，在 `ledger.SizeText`（依赖方向判据不许界面 import 引擎，
// 格式化函数放引擎里就会逼出第二份实现 —— 实测发生过）。这里只是转发，
// 保留历史调用点不破。
func HumanBytes(n int64) string { return ledger.SizeText(n) }

// CopyTree 递归复制目录（迁移工具用；装机链不走它 —— 那条从 zip 解出来）。
func CopyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if !pathinfo.Plain(info) {
			return fmt.Errorf("%s 是链接或重解析点，拒绝迁移", rel)
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			// 符号链接之类一律不搬：归墟的落位里只放真文件，
			// 否则复核口径（字节数）与现场都会含糊。
			return fmt.Errorf("%s 不是普通文件（%s）—— 只搬常规文件", rel, info.Mode())
		}
		return CopyFile(p, target)
	})
}

// CopyFile 复制单个文件，**按字节数复核**后才收口。
func CopyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("复制 %s 失败: %w", filepath.Base(from), err)
	}
	if written != st.Size() {
		return fmt.Errorf("复制 %s 字节数不符：源 %d，写 %d", filepath.Base(from), st.Size(), written)
	}
	return nil
}
