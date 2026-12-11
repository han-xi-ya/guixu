package main

import (
	"fmt"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
)

func runUninstall(args []string) error {
	root := dataroot.Root()
	var confirmation string
	var dry bool
	pos, err := parseArgs(args, map[string]*string{"--root": &root, "--confirm": &confirmation}, map[string]*bool{"--dry-run": &dry})
	if err != nil {
		return err
	}
	if len(pos) != 2 || (dry && confirmation != "") {
		return fmt.Errorf("用法：guixu uninstall <id> <版本> [--root PATH] [--dry-run | --confirm <id>@<版本>]")
	}
	p, err := engine.UninstallSlot(root).Uninstall(pos[0], pos[1], confirmation)
	if err != nil {
		return err
	}
	if confirmation == "" {
		fmt.Printf("计划（未写盘）：%s\n确认执行需加 --confirm %s@%s\n", p, p.ID, p.Version)
	} else {
		fmt.Printf("已卸载：%s (%s) %s，移除路径 %s。\n", p.Name, p.ID, p.Version, p.Path)
	}
	return nil
}
