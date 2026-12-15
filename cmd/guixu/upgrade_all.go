package main

import (
	"fmt"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
)

// takeRepeatedFlag 先摘掉可重复的值选项（--id X 可出现多次），
// 剩余参数交回 parseArgs 的共用口径（未知选项报错，绝不静默忽略）。
func takeRepeatedFlag(args []string, flag string) (rest, vals []string, err error) {
	rest = make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] != flag {
			rest = append(rest, args[i])
			continue
		}
		if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
			return nil, nil, fmt.Errorf("%s 缺参数", flag)
		}
		i++
		vals = append(vals, args[i])
	}
	return rest, vals, nil
}

// runUpgradeAll 是"一键升级"的批量 CLI 位：逐家查上游，可升的每家都走
// 完整装链（官方摘要 + 落位校验一律不降）；部分失败退非零，不演成全成功。
func runUpgradeAll(args []string) error {
	rest, ids, err := takeRepeatedFlag(args, "--id")
	if err != nil {
		return err
	}
	var root string
	dry := false
	pos, err := parseArgs(rest, map[string]*string{"--root": &root},
		map[string]*bool{"--dry-run": &dry})
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("upgrade-all 不吃位置参数（跑 guixu 看用法）")
	}
	h := hostFor(root, false)
	led, err := ledger.ReadOwnLedger(h.OwnRoot)
	if err != nil {
		return err
	}
	targets := make(map[string]string)
	if len(ids) == 0 {
		for id, e := range led.Entries {
			if e != nil && len(e.Versions) != 0 {
				targets[id] = e.ActiveVersion
			}
		}
	} else {
		for _, id := range ids {
			active := ""
			if e, ok := led.Entries[id]; ok && e != nil {
				active = e.ActiveVersion
			}
			targets[id] = active
		}
	}
	if len(targets) == 0 {
		fmt.Println("账本里没有已托管的多家可批量升级。")
		return nil
	}
	mode := "每家走完整装链"
	if dry {
		mode = "dry-run 只列计划，不下载不写盘"
	}
	fmt.Printf("批量升级 %d 家（%s）：\n", len(targets), mode)
	items := engine.UpgradeHosted(h, targets, dry, func(it engine.UpgradeItem) {
		fmt.Println("  " + it.String())
	})
	fmt.Println(engine.UpgradeSummary(items))
	for _, n := range repointUpgradedMCP(h.OwnRoot, items) {
		fmt.Println("  " + n)
	}
	if _, _, _, _, failed := engine.UpgradeCounts(items); failed > 0 {
		return fmt.Errorf("批量升级部分失败（%d/%d 家没成）—— 逐条原因见上", failed, len(items))
	}
	return nil
}

// runPrune 是"旧版清理"的 CLI 位：以生效版本为保留锚，默认只预览占用明细，
// --confirm 才按卸载口径删除（只删托管版本目录，不碰外部共享数据）。
func runPrune(args []string) error {
	rest, ids, err := takeRepeatedFlag(args, "--id")
	if err != nil {
		return err
	}
	var root string
	dry, confirm := false, false
	pos, err := parseArgs(rest, map[string]*string{"--root": &root},
		map[string]*bool{"--dry-run": &dry, "--confirm": &confirm})
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return fmt.Errorf("prune 不吃位置参数（跑 guixu 看用法）")
	}
	if dry && confirm {
		return fmt.Errorf("--dry-run 与 --confirm 互斥：预览还是动手，总得先想清楚")
	}
	items, err := engine.PruneHosted(rootOr(root), ids, !confirm, func(it engine.PruneItem) {
		fmt.Println("  " + it.String())
	})
	if err != nil {
		return err
	}
	fmt.Println(engine.PruneSummary(items))
	if !confirm {
		fmt.Println("  （未删除任何字节；核对以上明细后加 --confirm 才动手）")
	}
	_, _, _, failed, held := engine.PruneCounts(items)
	if failed > 0 || held > 0 {
		return fmt.Errorf("清理旧版未全部完成（删除失败 %d · 未动的家 %d）—— 逐条原因见上", failed, held)
	}
	return nil
}

// rootOr 定住清理哪家根：--root 优先，否则当前数据根（与账本同一口径）。
func rootOr(root string) string {
	if root == "" {
		return dataroot.Root()
	}
	return root
}
