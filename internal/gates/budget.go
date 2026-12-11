package gates

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// sprintf 是 fmt.Sprintf 的短别名（这个包里用得很多）。
func sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}

// statDir 看目录在不在。
func statDir(dir string) (os.FileInfo, error) {
	return os.Stat(dir)
}

// readDir 列出目录下的**子目录名**（已排序）。
func readDir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func countLines(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	text := strings.TrimRight(string(b), "\n")
	if text == "" {
		return 0, nil
	}
	return strings.Count(text, "\n") + 1, nil
}

// ExeBudgetMiB 是产物体积预算（MiB）。
//
// 2026-12-10 修订 12 → 15：**UPX 退役**。实测加壳只换 9.7 MiB 磁盘，
// 代价是加载器把整个镜像解成私有内存——专用工作集 30.7 → 73.7 MiB
// （任务管理器口径，tools/proc-mem.ps1 可复测），赔本交易；产物回归单份未压缩。
//
// 原线由首发实测定（裸壳 5.54 MiB，留 ~6.5 MiB
// 给真实功能）。与旧家的 15 MiB 撞数是巧合，**不是照抄**——那是 Rust 侧按
// `strip/opt-level=s/lto=fat/codegen-units=1` 四条前提压出来的数，Go 侧前提
// 完全不同。
//
// 2026-12-11 修订 15 → 20：内置功能页要 go:embed 第三方 `TaskbarTB.exe`
// （任务栏透明，284 KiB，机主裁定作为内置而非托管）。为给内置美术/字体/
// 随附 exe 留空间，预算上浮到 20 MiB；仍是"未压缩产物 + 一档余量"的口径，
// 不是放松纪律。超限仍判红。
const ExeBudgetMiB = 20

// MemBudgetMiB 是开窗后空闲工作集预算（MiB）。
//
// 由第一仗实测定：hello 43.4 MiB / 2560×1440 46.2 MiB。
// 旧实现68.1 MiB 已是有数的上限。
const MemBudgetMiB = 70

// ExeBudget 是产物体积闸。
//
// 对应旧实现`xtask/src/gate.rs` 的 `gate(size)`。
//
// **产物不在就明说跳过，不拿"没测到"当通过**（旧实现那条纪律，兼红线 E3）。
func ExeBudget() Result {
	return exeBudget(filepath.Join(RepoRoot, "build", "guixu.exe"))
}

func exeBudget(exe string) Result {
	info, err := os.Lstat(exe)
	if os.IsNotExist(err) {
		return Result{
			Name:    "exe-budget",
			Skipped: true,
			Message: exe + " 不在（请按 README 构建 GUI 发布版）—— 跳过 ≠ 通过",
		}
	}
	if err != nil {
		return Result{Name: "exe-budget", Message: err.Error()}
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return Result{Name: "exe-budget", Message: exe + " 不是非空普通文件"}
	}
	bytes := info.Size()
	budget := int64(ExeBudgetMiB) * 1024 * 1024
	if bytes > budget {
		return Result{
			Name: "exe-budget",
			Message: sprintf("宿主 exe %.2f MiB 超预算 %d MiB（超出 %.2f MiB）",
				float64(bytes)/(1024*1024), ExeBudgetMiB, float64(bytes-budget)/(1024*1024)),
		}
	}
	if err := checkWindowsGUI(exe); err != nil {
		return Result{Name: "exe-budget", Message: sprintf("%s 不是 Windows GUI EXE：%v", exe, err)}
	}
	return Result{
		Name: "exe-budget", OK: true,
		Message: sprintf("宿主 exe %.2f MiB ≤ 预算 %d MiB（余量 %.2f MiB）",
			float64(bytes)/(1024*1024), ExeBudgetMiB, float64(budget-bytes)/(1024*1024)),
	}
}

func checkWindowsGUI(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// Only the DOS/PE headers are needed; do not load symbols or sections.
	var dos [64]byte
	if _, err := f.ReadAt(dos[:], 0); err != nil {
		return err
	}
	if string(dos[:2]) != "MZ" {
		return fmt.Errorf("缺少 MZ 签名")
	}
	offset := int64(binary.LittleEndian.Uint32(dos[60:]))
	var hdr [24 + 70]byte // signature, COFF header, optional header through Subsystem
	if _, err := f.ReadAt(hdr[:], offset); err != nil {
		return err
	}
	u16 := binary.LittleEndian.Uint16
	if offset < 64 || string(hdr[:4]) != "PE\x00\x00" || u16(hdr[6:]) == 0 || u16(hdr[20:]) < 70 {
		return fmt.Errorf("无效 PE 文件头")
	}
	if flags := u16(hdr[22:]); flags&2 == 0 || flags&0x2000 != 0 {
		return fmt.Errorf("PE 不是可执行主程序")
	}
	if magic := u16(hdr[24:]); magic != 0x10b && magic != 0x20b {
		return fmt.Errorf("无效 PE 可选头")
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if offset+24+int64(u16(hdr[20:]))+40*int64(u16(hdr[6:])) > info.Size() {
		return fmt.Errorf("PE 节表不完整")
	}
	if subsystem := u16(hdr[24+68:]); subsystem != 2 {
		return fmt.Errorf("PE subsystem=%d，要求 Windows GUI", subsystem)
	}
	return nil
}
