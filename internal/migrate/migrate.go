// Package migrate 管"导入本机已有副本"这一条路：把盘上现成的便携目录
// 收进归墟的托管落位并记账（界面入口见「导入本地」）。
//
// 正路仍是 internal/engine/host.go（自己取数、自己校验、自己落位）；
// 本包只处理机主**显式指定源目录**的收纳，不猜、不搜。
// 本包不硬编码任何软件名 —— 差异只在 spec 包里。
package migrate

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/platform/windows/pathinfo"
	"guixu/internal/spec"
)

// Mover 是本机副本的收纳执行体。
type Mover struct {
	// OwnRoot 是归墟自己的数据根。
	OwnRoot string
	// From 是机主显式指定的源目录。
	From string
	// Now 注入时钟（测试要确定性）。
	Now func() time.Time
}

// Plan 是一次收纳的计划/结果（预览与真收共用一个形状）。
type Plan struct {
	ID      string
	Version string
	// From 是源目录的实际路径。
	From string
	// Source 是源标签，只为让人看得懂。
	Source string
	// To 是归墟里的目标目录。
	To string
	// Anchor 是复核用的锚点相对路径（可能在单层包装目录里）。
	Anchor string
	// SingleFile 表示源是单个可执行文件（spec.Quirks.SingleFileImport），
	// 落位时按锚点名复制这一个文件，不再整目录搬运。
	SingleFile bool
	Files      int
	Bytes      int64
	DryRun     bool
	Done       bool
}

// String 给人看的一行计划。
func (p *Plan) String() string {
	verb := "将要收"
	if p.Done {
		verb = "已收"
	}
	return fmt.Sprintf("%s %s %s：%s（%s）→ %s，%d 个文件 / %s",
		verb, p.ID, p.Version, p.Source, p.From, p.To, p.Files, engine.HumanBytes(p.Bytes))
}

// PlanFor 算出计划（含源与规模），**一个字节都不写**。
func (a *Mover) PlanFor(s spec.Spec, version string) (*Plan, error) {
	if a.OwnRoot == "" {
		return nil, fmt.Errorf("导入需要归墟自己的数据根（OwnRoot 为空）")
	}
	if a.From == "" {
		return nil, fmt.Errorf("导入需要指定源目录（From 为空）")
	}
	src, err := ledger.ResolveRoot(a.From)
	if err != nil {
		return nil, fmt.Errorf("源路径解析不了：%w", err)
	}
	norm := engine.NormalizeVersion(version)
	dst := dataroot.VersionDirIn(a.OwnRoot, s.ID, norm)
	if engine.NonEmptyDir(dst) {
		return nil, &engine.AlreadyThereError{Path: dst}
	}
	info, statErr := os.Lstat(src)
	if statErr == nil && info.Mode().IsRegular() {
		if !s.Quirks.SingleFileImport {
			return nil, fmt.Errorf("源是文件，但 %s 不是单文件便携形态，请选包含程序文件的版本目录：%s", s.ID, src)
		}
		if !pathinfo.Plain(info) {
			return nil, fmt.Errorf("源文件是链接或重解析点，拒绝导入：%s", src)
		}
		if info.Size() == 0 {
			return nil, fmt.Errorf("源文件为空，不算可导入的版本：%s", src)
		}
		if s.Layout.Anchor == "" || !filepath.IsLocal(s.Layout.Anchor) {
			return nil, fmt.Errorf("spec %q 没声明可用的落位锚点", s.ID)
		}
		return &Plan{
			ID: s.ID, Version: norm, From: src, Source: "指定", To: dst,
			Anchor: filepath.Clean(s.Layout.Anchor), Files: 1, Bytes: info.Size(),
			SingleFile: true,
		}, nil
	}
	if !engine.NonEmptyDir(src) {
		return nil, fmt.Errorf("源目录不存在或是空目录：%s", src)
	}
	anchor, err := engine.AnchorPath(src, s)
	if err != nil {
		return nil, err
	}
	files, bytes, err := engine.CountTree(src)
	if err != nil {
		return nil, err
	}
	return &Plan{
		ID: s.ID, Version: norm, From: src, Source: "指定", To: dst,
		Anchor: anchor, Files: files, Bytes: bytes,
	}, nil
}

// place 真收：复制到中间态目录 → 复核 → 改名到位 → 写账。
//
// 改名与记账走装机共用的写入流程；记账失败就撤回新落位。
func (a *Mover) place(s spec.Spec, plan *Plan, book *ledger.OwnLedger) (err error) {
	if engine.NonEmptyDir(plan.To) {
		return &engine.AlreadyThereError{Path: plan.To}
	}

	tmp, finish, err := dataroot.BeginStaging(plan.To)
	if err != nil {
		return err
	}
	defer finish(&err)

	if plan.SingleFile {
		if err := engine.CopyFile(plan.From, filepath.Join(tmp, s.Layout.Anchor)); err != nil {
			return fmt.Errorf("复制失败（未落位）: %w", err)
		}
	} else if err := engine.CopyTree(plan.From, tmp); err != nil {
		return fmt.Errorf("复制失败（未落位）: %w", err)
	}
	files, bytes, err := engine.CountTree(tmp)
	if err != nil {
		return fmt.Errorf("复核临时目录失败: %w", err)
	}
	if files != plan.Files || bytes != plan.Bytes {
		return fmt.Errorf(
			"复核不一致，导入作废：源 %d 个文件 / %d 字节，副本 %d 个文件 / %d 字节",
			plan.Files, plan.Bytes, files, bytes)
	}
	anchor, err := engine.AnchorPath(tmp, s)
	if err != nil {
		return fmt.Errorf("复核副本失败（未落位）: %w", err)
	}
	if anchor != plan.Anchor {
		return fmt.Errorf("复核时锚点位置改变：%s → %s（未落位）", plan.Anchor, anchor)
	}
	if err := book.CommitPlacement(a.OwnRoot, plan.ID, plan.Version, tmp, ledger.TakeoverRecord{
		Kind:    ledger.KindAdopt,
		FromDir: plan.From,
		Files:   files,
		Bytes:   bytes,
		At:      a.now().Format(time.RFC3339),
	}); err != nil {
		return err
	}
	plan.Done = true
	plan.Files, plan.Bytes = files, bytes
	return nil
}

func (a *Mover) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}
