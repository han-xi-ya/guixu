// Package unpack 是归墟**自己**的解包层（当前只有 zip 一档，实测口径见下）。
//
// # 为什么不能直接用一句 os.Untar/zip 循环了事
//
// 三条真出过事的闸，全是旧实现（以及整个行业）用事故换来的结论
// （参考 旧实现`internal/artifact` 的 UnpackZip：ZipSlip / 炸弹 / CRC 三道）：
//
//  1. **ZipSlip**：资产里可以有 `../../windows/x.txt` 这种条目名，
//     照着写文件就能写到目标目录之外 —— 必须逐条把条目名**清洗后判定仍在目录内**。
//  2. **解压炸弹**：1 MB 的 zip 里塞 100 GB 的文件，或者 40 万个空文件把 inode 吃光 ——
//     必须限**单文件上限 / 总字节上限 / 条目数上限**。
//  3. **符号链接与非常规条目**：解出个 symlink 指向系统目录，等于把写权限交出去 ——
//     归墟的落位里**只许有普通文件与普通目录**，其它一律拒（不是跳过，是失败）。
//
// CRC 由标准库 archive/zip 在读取时逐条校验，不用我们另写（写一份重复口径反而危险）。
//
// # 为什么只做 zip
//
// 实测上游形态：airsnip 的 Release 挂的是 `-win-x64.zip`（便携包）。
// msi/msix/rar5/nsis 那些档**没有实证需求就不写实现**（红线 A2：
// 没有取证过的判据等于没判据），spec 里 `Asset.Kind` 出现 zip 之外的值时本包明说不支持。
package unpack

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ErrUnsupportedKind 表示这一档包形态归墟还没实现。
var ErrUnsupportedKind = errors.New("该包形态尚未支持（当前只实现 zip）")

// Limits 是解压闸门的上限。
type Limits struct {
	// MaxFileBytes 单个文件的上限（默认 512 MiB）。
	MaxFileBytes int64
	// MaxTotalBytes 解出来的总字节上限（默认 2 GiB）。
	MaxTotalBytes int64
	// MaxEntries 条目数上限（默认 20000）。
	MaxEntries int
}

// DefaultLimits 是给桌面软件便携包用的量级（实测 airsnip 整包约 2 MB）。
//
// 为什么定这么宽：这是**防爆**的闸，不是格式校验；定太紧会把正常的大软件判死，
// 定太松等于没有。2 GiB 已经远超任何一家托管软件的合理体量。
var DefaultLimits = Limits{
	MaxFileBytes:  512 << 20,
	MaxTotalBytes: 2 << 30,
	MaxEntries:    20000,
}

func (l Limits) withDefaults() Limits {
	if l.MaxFileBytes <= 0 {
		l.MaxFileBytes = DefaultLimits.MaxFileBytes
	}
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = DefaultLimits.MaxTotalBytes
	}
	if l.MaxEntries <= 0 {
		l.MaxEntries = DefaultLimits.MaxEntries
	}
	return l
}

// Stat 是一次解包的读数（引擎复核与记账都要用）。
type Stat struct {
	Files  int
	Dirs   int
	Bytes  int64
	TopDir string // 若整包被唯一一层目录包着，这里是那个目录名（否则空）
}

// Zip 把 zip 解到 dstDir，全程过三道闸。
//
// dstDir 必须**不存在或为空** —— 往一个已有内容的目录里解包，会让"哪些文件是
// 这次装进来的"说不清（红线 B5 的温床）。
func Zip(srcZip, dstDir string, lim Limits) (*Stat, error) {
	lim = lim.withDefaults()

	if err := os.MkdirAll(longPath(dstDir), 0o755); err != nil {
		return nil, fmt.Errorf("建解包目录失败: %w", err)
	}
	if entries, err := os.ReadDir(longPath(dstDir)); err != nil {
		return nil, err
	} else if len(entries) > 0 {
		return nil, fmt.Errorf("解包目标 %s 不是空目录 —— 拒绝往里叠着解", dstDir)
	}

	r, err := zip.OpenReader(srcZip)
	if err != nil {
		return nil, fmt.Errorf("这不是一个能读的 zip（%s）: %w", filepath.Base(srcZip), err)
	}
	defer r.Close()

	// 先总量后逐个：条目数超限直接不开始解（炸弹的第一道是"根本不铺开"）
	if len(r.File) > lim.MaxEntries {
		return nil, fmt.Errorf("zip 条目数 %d 超上限 %d —— 不像一个软件的便携包",
			len(r.File), lim.MaxEntries)
	}
	var declared int64
	for _, f := range r.File {
		declared += int64(f.UncompressedSize64)
		if declared > lim.MaxTotalBytes {
			return nil, fmt.Errorf("zip 声明的解压总量超过上限 %d —— 拒解（解压炸弹形态）",
				lim.MaxTotalBytes)
		}
	}

	absDst, err := filepath.Abs(dstDir)
	if err != nil {
		return nil, err
	}
	st := &Stat{}
	for _, f := range r.File {
		// 归一条目名分隔符：不少 Windows 打包工具用反斜杠写条目名，而 zip 规范用正斜杠。
		// Go 的 zip 只把以 `/` 结尾的条目认成目录，反斜杠结尾的目录条目会被当成普通文件，
		// 于是先落出一个"目录名"的文件，再建其子目录就报"找不到路径"（QuickLook/escrcpy 实测踩过）。
		name := strings.ReplaceAll(f.Name, "\\", "/")
		// 清洗条目名 → 判定仍在目录内（ZipSlip 闸）
		target, err := safeJoin(absDst, name)
		if err != nil {
			return nil, err
		}
		lp := longPath(target)
		mode := f.Mode()
		isDir := strings.HasSuffix(name, "/") || mode.IsDir()
		switch {
		case isDir:
			if err := os.MkdirAll(lp, 0o755); err != nil {
				return nil, err
			}
			st.Dirs++
			continue
		case !mode.IsRegular():
			// symlink / 设备 / 管道：一律拒。归墟落位里只放常规文件与目录。
			return nil, fmt.Errorf("zip 里有非常规条目 %q（%s）—— 拒解", f.Name, mode)
		}

		if int64(f.UncompressedSize64) > lim.MaxFileBytes {
			return nil, fmt.Errorf("单文件 %q 声明 %d 字节，超上限 %d —— 拒解",
				f.Name, f.UncompressedSize64, lim.MaxFileBytes)
		}
		if err := os.MkdirAll(filepath.Dir(lp), 0o755); err != nil {
			return nil, err
		}
		written, err := extractOne(f, lp, lim.MaxFileBytes, lim.MaxTotalBytes-st.Bytes)
		if err != nil {
			return nil, err
		}
		st.Files++
		st.Bytes += written
	}
	st.TopDir = onlyWrapper(absDst)
	return st, nil
}

// extractOne 解一个文件，**边写边限流**（声明值可以被伪造，实写字节才是事实）。
func extractOne(f *zip.File, target string, perFile, leftOver int64) (int64, error) {
	rc, err := f.Open() // 标准库在这里做 CRC 校验（读到尾才知真假）
	if err != nil {
		return 0, fmt.Errorf("打开 zip 条目 %q 失败: %w", f.Name, err)
	}
	defer rc.Close()

	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	budget := perFile
	if leftOver < budget {
		budget = leftOver
	}
	// 多拷 1 字节：能读到第 budget+1 字节就说明超了，不用信声明值
	written, err := io.Copy(out, io.LimitReader(rc, budget+1))
	cerr := out.Close()
	if err != nil {
		return 0, fmt.Errorf("写 %q 失败: %w", filepath.Base(target), err)
	}
	if cerr != nil {
		return 0, fmt.Errorf("落盘 %q 失败: %w", filepath.Base(target), cerr)
	}
	if written > budget {
		return 0, fmt.Errorf("条目 %q 实写字节超过上限 %d —— 拒解（声明与实际不符）",
			f.Name, budget)
	}
	return written, nil
}

// safeJoin 把 zip 条目名清洗成目标目录下的安全路径。
//
// 挡住四种花活：绝对路径、盘符、`..` 上跳、以及 Windows 的反斜杠写法。
func safeJoin(root, name string) (string, error) {
	n := filepath.FromSlash(strings.TrimSpace(name))
	if n == "" {
		return "", fmt.Errorf("zip 里有空条目名")
	}
	if filepath.IsAbs(n) || (len(n) >= 2 && n[1] == ':') || n[0] == '/' || n[0] == '\\' {
		// 三种"绝对/根相对"写法都要拒：POSIX 的 `/abs`、Windows 的 `C:\`、
		// 以及根相对 `\abs`。最后一种在 Windows 上 Join 之后**看起来**没逃出去
		// （被拼成目标目录下的子路径），但那是把一个声称绝对的条目
		// 悄悄改写成相对 —— 静默改写比报错更坏（红线 A1 同族）。
		return "", fmt.Errorf("zip 条目 %q 是绝对或根相对路径 —— 拒解（ZipSlip）", name)
	}
	clean := filepath.Clean(n)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("zip 条目 %q 往上跳出目标目录 —— 拒解（ZipSlip）", name)
	}
	target := filepath.Join(root, clean)
	// 再核一次事实：拼接后的绝对路径必须仍在 root 之下
	rp, err := filepath.Rel(root, target)
	if err != nil || rp == ".." || strings.HasPrefix(rp, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("zip 条目 %q 落在目标目录之外 —— 拒解（ZipSlip）", name)
	}
	return target, nil
}

// onlyWrapper 判断"整包被唯一一层目录包着"（实测口径：exe 可在根或单层包装目录）。
//
// 返回那个目录名；不满足"唯一"（还有平级文件）时返回空串。
func onlyWrapper(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return ""
	}
	return entries[0].Name()
}

// PromoteWrapper 把唯一包装层里的内容上提到 dst 根，让**锚点永远在版本目录根部**。
//
// 为什么要上提而不是记一个"相对子路径"：界面与引擎多处要用可执行文件路径
// （起进程、算 exe 自哈希、卸载在场判定）。让"锚点在根"成为落位契约的一部分，
// 比每个消费者都去读一遍包装层名字便宜，也少一处可能不一致的口径。
// 判据 own-layout 据此可以只查 `<版本目录>/<锚点>`。
func PromoteWrapper(dir string) (promoted string, err error) {
	w := onlyWrapper(dir)
	if w == "" {
		return "", nil
	}
	src := filepath.Join(dir, w)
	entries, err := os.ReadDir(src)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if err := os.Rename(filepath.Join(src, e.Name()), filepath.Join(dir, e.Name())); err != nil {
			return "", fmt.Errorf("上提包装层 %s 的内容失败: %w", w, err)
		}
	}
	if err := os.Remove(src); err != nil {
		return "", fmt.Errorf("包装层 %s 空了却删不掉: %w", w, err)
	}
	return w, nil
}
