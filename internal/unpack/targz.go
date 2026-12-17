package unpack

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TarGz 解包到调用方私有的暂存目录，目标必须不存在或为空。错误时调用方应丢弃暂存目录。
// 除包内条目数外，MaxEntries 也限制落地的文件与目录总数（包括隐式父目录）。
func TarGz(ctx context.Context, src, dstDir string, lim Limits) (*Stat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lim = lim.withDefaults()
	root, err := filepath.Abs(dstDir)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	compressed := bufio.NewReader(tarGzContextReader{ctx, f})
	gz, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, fmt.Errorf("打开 gzip: %w", err)
	}
	defer gz.Close()
	// 独立发布包是单个 gzip 成员；不接受拼接成员来绕过解压字节的限额。
	gz.Multistream(false)

	if err := os.MkdirAll(longPath(root), 0o755); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(longPath(root)); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("解包目标 %s 不是普通目录", dstDir)
	}
	if entries, err := os.ReadDir(longPath(root)); err != nil {
		return nil, err
	} else if len(entries) != 0 {
		return nil, fmt.Errorf("解包目标 %s 不是空目录", dstDir)
	}

	// 文件内容按声明大小单独给额度。其余解压数据（含 tar.Reader 内部消费的
	// PAX/GNU 扩展、对齐字节和结束填充）只能用这份额度，不能借用文件预算。
	const recordPadding = 64 << 10
	const entryOverhead = 4 << 10
	budget := int64(math.MaxInt64)
	if int64(lim.MaxEntries) <= (budget-recordPadding-1)/entryOverhead {
		budget = recordPadding + int64(lim.MaxEntries)*entryOverhead + 1 // 多一字节探测超限
	}
	stream := &io.LimitedReader{R: tarGzContextReader{ctx, gz}, N: budget}
	tr := tar.NewReader(stream)
	paths := tarGzPaths{children: make(map[string]*tarGzPath), left: lim.MaxEntries}
	st := &Stat{}
	buf := make([]byte, 32<<10)
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if stream.N == 0 {
			return nil, fmt.Errorf("tar 解压流结构数据超过上限")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取 tar 条目: %w", err)
		}
		if entries == lim.MaxEntries {
			return nil, fmt.Errorf("tar 条目数超过上限 %d", lim.MaxEntries)
		}
		isDir := h.Typeflag == tar.TypeDir
		if h.Typeflag != tar.TypeReg && !isDir {
			return nil, fmt.Errorf("tar 条目 %q 不是常规文件或目录（类型 %q）", h.Name, h.Typeflag)
		}
		for key := range h.PAXRecords {
			if strings.HasPrefix(key, "GNU.sparse.") {
				return nil, fmt.Errorf("tar 不支持稀疏文件 %q", h.Name)
			}
		}
		if isDir && h.Size != 0 {
			return nil, fmt.Errorf("tar 目录 %q 不应包含数据", h.Name)
		}
		if h.Size > lim.MaxFileBytes {
			return nil, fmt.Errorf("tar 单文件 %q 超过上限 %d 字节", h.Name, lim.MaxFileBytes)
		}
		if h.Size > lim.MaxTotalBytes-st.Bytes {
			return nil, fmt.Errorf("tar 文件总量超过上限 %d 字节", lim.MaxTotalBytes)
		}
		name, err := tarGzName(h.Name, isDir)
		if err != nil {
			return nil, err
		}
		if name == "." {
			continue // tar -C DIR . 常带有目标根目录自身的条目
		}
		target, err := safeJoin(root, name)
		if err != nil {
			return nil, err
		}
		if err := paths.add(ctx, root, name, isDir); err != nil {
			return nil, err
		}
		if isDir {
			st.Dirs++
			continue
		}
		stream.N += min(h.Size, math.MaxInt64-stream.N)
		if err := writeTarGzFile(tr, longPath(target), buf); err != nil {
			return nil, fmt.Errorf("解包 tar 文件 %q: %w", h.Name, err)
		}
		st.Files++
		st.Bytes += h.Size // archive/tar 的 Reader 只给出该文件数据，短读会报错
	}

	// tar 在结束块就返回 EOF，只有继续读完 gzip 才会校验其尾部 CRC 和长度。
	// 允许打包器的零填充，不允许 tar 结束块后还有其它负载。
	for {
		n, err := stream.Read(buf)
		if stream.N == 0 {
			return nil, fmt.Errorf("tar 解压流结构数据超过上限")
		}
		if bytes.Count(buf[:n], []byte{0}) != n {
			return nil, fmt.Errorf("tar 结束块后有非零数据")
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("读取 gzip 尾部: %w", err)
		}
	}
	if _, err := compressed.ReadByte(); err != io.EOF {
		if err != nil {
			return nil, fmt.Errorf("读取 gzip 结束位置: %w", err)
		}
		return nil, fmt.Errorf("gzip 成员结束后有多余数据")
	}
	st.TopDir = onlyWrapper(longPath(root))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return st, nil
}

type tarGzContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r tarGzContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func writeTarGzFile(src io.Reader, target string, buf []byte) error {
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	// 只暴露 Write，避免 os.File.ReadFrom 绕开整轮解包复用的缓冲区。
	_, err = io.CopyBuffer(struct{ io.Writer }{out}, src, buf)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func tarGzName(raw string, dir bool) (string, error) {
	name := strings.ReplaceAll(raw, "\\", "/")
	if dir && (name == "." || name == "./") {
		return ".", nil
	}
	name = strings.TrimPrefix(name, "./")
	if dir {
		name = strings.TrimSuffix(name, "/")
	}
	if !utf8.ValidString(name) || strings.TrimSpace(name) != name {
		return "", fmt.Errorf("tar 条目路径 %q 不合法", raw)
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part[0] == ' ' || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") ||
			strings.ContainsAny(part, `<>:"|?*`) || strings.ContainsFunc(part, func(r rune) bool { return r < 32 }) ||
			isTarGzDeviceName(part) {
			return "", fmt.Errorf("tar 条目路径 %q 不安全", raw)
		}
	}
	return name, nil
}

func isTarGzDeviceName(part string) bool {
	base, _, _ := strings.Cut(part, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$", "CLOCK$":
		return true
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		switch base[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return true
		}
	}
	return false
}

// 按组件记录路径：隐式父目录也参与大小写冲突检查，且不必存储完整路径前缀。
type tarGzPath struct {
	name     string
	dir      bool
	children map[string]*tarGzPath
}

type tarGzPaths struct {
	children map[string]*tarGzPath
	left     int
}

func (p *tarGzPaths) add(ctx context.Context, root, name string, dir bool) error {
	children := p.children
	for rest := name; ; {
		part, next, hasNext := strings.Cut(rest, "/")
		wantDir := dir || hasNext
		key := strings.Map(tarGzFold, part)
		child := children[key]
		if child != nil {
			if !wantDir || !child.dir || child.name != part {
				return fmt.Errorf("tar 条目路径 %q 重复或冲突", name)
			}
		} else {
			if p.left == 0 {
				return fmt.Errorf("tar 落地文件和目录数超过上限")
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if wantDir {
				prefix := name[:len(name)-len(rest)+len(part)]
				// 不用 MkdirAll：未知路径必须新建，不能复用文件系统别名（如 DOS 短文件名）。
				if err := os.Mkdir(longPath(filepath.Join(root, filepath.FromSlash(prefix))), 0o755); err != nil {
					return err
				}
			}
			spelling := strings.Clone(part)
			if key == part {
				key = spelling
			}
			child = &tarGzPath{name: spelling, dir: wantDir}
			children[key] = child
			p.left--
		}
		if !hasNext {
			return nil
		}
		if child.children == nil {
			child.children = make(map[string]*tarGzPath)
		}
		children, rest = child.children, next
	}
}

func tarGzFold(r rune) rune {
	// SimpleFold 按递增顺序遍历同一折叠组，回绕时得到该组最小的码点。
	for next := unicode.SimpleFold(r); ; r, next = next, unicode.SimpleFold(next) {
		if next <= r {
			return next
		}
	}
}
