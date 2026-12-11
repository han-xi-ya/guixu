package main

// selfupdate.go 把"归墟给自己升级"接到与托管软件同一套上游取数上：
// 检查 = 读最新正式版与注入的 Version 比对，翻成界面六档之一；
// 执行 = Plan → Download → Apply →（仅 GUI）Relaunch，全链零件在 internal/selfupdate。
//
// 话术只有一份源：六档归类在 internal/selfupdate.Classify（表在 ui），
// 这里是装配层——repoURL/Version 这些装配数据不进引擎包，边界不反过来。
// 红线两条照旧：比对不出的档位如实报"无法比较"；不验摘要不落位、
// 替换失败绝不半新半旧、CLI 不自动重启。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/ledger"
	"guixu/internal/selfupdate"
	"guixu/internal/ui"
)

func selfUpdateCheck() (ui.UpdateOutcome, string) {
	owner, repo := splitRepoURL(repoURL)
	if owner == "" || repo == "" {
		return ui.UpdateUncomparable, "仓库地址解析失败：" + repoURL
	}
	rels, _, err := artifact.New().Releases(owner, repo)
	if err != nil {
		return ui.UpdateUnreachable, err.Error()
	}
	return selfupdate.Classify(rels, Version)
}

// classifySelfUpdate 是薄接：归类逻辑已挪进 internal/selfupdate（执行链与检查
// 共用一份判据），既有测试与调用方继续从这里进。
func classifySelfUpdate(rels []artifact.Release, current string) (ui.UpdateOutcome, string) {
	return selfupdate.Classify(rels, current)
}

// splitRepoURL 从主页 URL 取 owner/repo（只认 github.com，别的地址不编）。
func splitRepoURL(url string) (string, string) {
	slug := strings.TrimPrefix(url, "https://github.com/")
	slug = strings.TrimPrefix(slug, "http://github.com/")
	if slug == url {
		return "", ""
	}
	parts := strings.SplitN(strings.Trim(slug, "/"), "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", ""
	}
	return parts[0], parts[1]
}

// selfUpdateTake 取计划、下载校验并落位（GUI 钮与 CLI 共用；report 收分段进展
// 话术，nil = 静默）。返回当前 exe 路径，供重启交接。
func selfUpdateTake(report func(string)) (string, error) {
	owner, repo := splitRepoURL(repoURL)
	if owner == "" || repo == "" {
		return "", fmt.Errorf("仓库地址解析失败：%s", repoURL)
	}
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("认不出自己在哪：%w", err)
	}
	client := artifact.New()
	plan, err := selfupdate.BuildPlan(client, owner, repo, Version)
	if err != nil {
		return "", err
	}
	say := func(text string) {
		if report != nil {
			report(text)
		}
	}
	say(fmt.Sprintf("正在下载 %s（%s），下载全程逐字节校验官方摘要…",
		plan.Version, ledger.SizeText(plan.Size)))
	path, size, err := selfupdate.Download(context.Background(), client, plan,
		filepath.Join(dataroot.Root(), "cache", "selfupdate"))
	if err != nil {
		return "", fmt.Errorf("下载校验失败：%w", err)
	}
	say(fmt.Sprintf("官方摘要相符（%s），正在替换程序文件…", ledger.SizeText(size)))
	if err := selfupdate.Apply(exe, path); err != nil {
		return "", err
	}
	return exe, nil
}

// runSelfUpdate 是 `guixu selfupdate [--dry-run]`：
// 下载 → 校验 → 替换，**不自动重启**（CLI 场景没有窗口交接问题，
// 本进程跑完即退，下次启动自然吃到新版）。
func runSelfUpdate(args []string) error {
	dry := false
	rest, err := parseArgs(args, nil, map[string]*bool{"--dry-run": &dry})
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("selfupdate 不接受位置参数：%s（跑 guixu help 看用法）", strings.Join(rest, " "))
	}
	owner, repo := splitRepoURL(repoURL)
	if owner == "" || repo == "" {
		return fmt.Errorf("仓库地址解析失败：%s", repoURL)
	}
	plan, err := selfupdate.BuildPlan(artifact.New(), owner, repo, Version)
	if err != nil {
		var oe *selfupdate.OutcomeError
		if errors.As(err, &oe) && oe.Outcome == ui.UpdateUpToDate {
			fmt.Printf("已是最新：当前 %s\n", Version)
			return nil
		}
		return err
	}
	fmt.Printf("当前 %s → 目标 %s\n包：%s（%s）\n官方摘要：sha256:%s\n",
		Version, plan.Version, plan.AssetName, ledger.SizeText(plan.Size), plan.Digest)
	if dry {
		fmt.Println("（--dry-run：到此为止，未下载未写盘）")
		return nil
	}
	exe, err := selfUpdateTake(func(text string) { fmt.Println(text) })
	if err != nil {
		return err
	}
	fmt.Println("替换完成：下次启动 guixu 即为新版（本次未自动重启）。")
	fmt.Printf("旧版暂存于 %s，将在下次启动时自动清理。\n", selfupdate.OldPath(exe))
	return nil
}

// wireSelfUpdate 给关于页接上「更新并重启」：整链跑在 ui.startSelfUpdate 投出的
// 后台 goroutine 里（钮的 busy 态与分段回显都在界面层），成功就位后等 2 秒让
// 话术在屏上落稳，再拉新实例、主动让锁、退出——旧进程不咽气，新实例抢不到锁。
func wireSelfUpdate(settings *ui.SettingsPanel, releaseLock func()) {
	settings.OnSelfUpdate = func(report func(string)) error {
		exe, err := selfUpdateTake(report)
		if err != nil {
			return err
		}
		report("已就位，即将重启")
		time.Sleep(2 * time.Second)
		if err := selfupdate.Relaunch(exe); err != nil {
			return fmt.Errorf("新版已就位，但拉起失败：%w（关闭当前窗口后重新打开即为新版）", err)
		}
		releaseLock()
		os.Exit(0)
		return nil // 走不到：进程已在这里结束
	}
}
