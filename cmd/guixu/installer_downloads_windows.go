package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
	"guixu/internal/artifact"
	"guixu/internal/dataroot"
	"guixu/internal/platform/windows/filepin"
	"guixu/internal/platform/windows/procexec"
	"guixu/internal/spec"
	gui "guixu/internal/ui"
)

var installerVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+){2,3}(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$`)

type installerRelease struct {
	version, digest string
	pre             bool
	asset           artifact.Asset
}

func installerCandidates(s spec.Spec, releases []artifact.Release) []installerRelease {
	var result []installerRelease
	prefix := strings.TrimSuffix(s.Update.TagGlob, "*")
	for _, r := range releases {
		v, ok := strings.CutPrefix(r.TagName, prefix)
		if r.Draft || !ok || !installerVersion.MatchString(v) {
			continue
		}
		name := strings.ReplaceAll(s.Asset.Pattern, "{version}", v)
		var a artifact.Asset
		count := 0
		for _, candidate := range r.Assets {
			if strings.EqualFold(candidate.Name, name) {
				a = candidate
				count++
			}
		}
		digest, err := artifact.AssetDigest(a)
		if count == 1 && err == nil && a.Size > 0 && a.URL != "" {
			result = append(result, installerRelease{v, digest, r.Prerelease, a})
		}
	}
	return result
}

func saveInstaller(ctx context.Context, client *artifact.Client, root, id string, r installerRelease, report func(int64, int64)) (dir string, err error) {
	dir = filepath.Join(root, "cache", "installers", id, r.version)
	stage, finish, err := dataroot.BeginStaging(dir)
	if err != nil {
		return "", err
	}
	defer finish(&err)
	if _, e := os.Lstat(dir); e == nil {
		return "", fmt.Errorf("缓存目录已存在，未覆盖：%s", dir)
	} else if !errors.Is(e, os.ErrNotExist) {
		return "", e
	}
	_, err = client.FetchContext(ctx, r.asset, r.digest, filepath.Join(stage, r.asset.Name), report)
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = os.Rename(stage, dir); err != nil {
		return "", err
	}
	return dir, nil
}

func installerDownloads(s spec.Spec, inv *app.Invalidator) func(ui.C) {
	client := artifact.New()
	client.CacheFile = dataroot.ReleasesCacheFile() // 清单缓存跨重启复用（限流止血）
	var list ipJob[[]installerRelease]
	var download ipJob[string]
	var progress *gui.DownloadProgress
	var cacheNote, openError string
	var versions []string
	var shownRoot, confirm, scanError string
	var action ipJob[string]
	var wizard <-chan wizardUpdate
	var wizardNote string
	refresh := func(root string) {
		rows, err := cachedInstallerVersions(root, s)
		versions, shownRoot, confirm, scanError = rows, root, "", ""
		if err != nil {
			scanError = err.Error()
		}
	}
	loadList := func() {
		list.start(inv.Invalidate, time.Minute, func(context.Context) ([]installerRelease, error) {
			rs, stale, err := client.Releases(s.Source.Owner, s.Source.Name)
			if err != nil {
				return nil, err
			}
			if stale {
				return nil, errors.New("官方发布源不可达，请稍后刷新")
			}
			return installerCandidates(s, rs), nil
		})
	}
	return func(c ui.C) {
		list.poll()
		wasDownloading, wasActing := download.done != nil, action.done != nil
		action.poll()
		download.poll()
		select {
		case update := <-wizard:
			wizardNote = update.note
			if update.final {
				wizard = nil
			} else {
				inv.Invalidate()
			}
		default:
		}
		root := dataroot.Root()
		if shownRoot != root || (wasDownloading && download.done == nil) || (wasActing && action.done == nil) {
			refresh(root)
		}
		busy := action.done != nil || download.done != nil || wizard != nil
		ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "本地安装包缓存").Bold().Grow(1)
			if len(versions) > 0 {
				gui.Badge(c, "本地 "+strconv.Itoa(len(versions))+" 个缓存", gui.BadgeNeutral)
			}
			if gui.Button(c.Key("refresh-cache"), "刷新缓存列表", gui.ButtonInline).Ghost().Disabled(busy).Clicked() {
				refresh(root)
			}
		})
		if scanError != "" {
			ui.Wrap(c, scanError)
		} else if len(versions) == 0 {
			ui.Wrap(c, "没有已缓存版本。")
		}
		for _, version := range versions {
			v := version
			row := c.Key("cache-" + v)
			ui.Text(row, v)
			if gui.Button(row.Key("folder"), "打开安装包目录", gui.ButtonInline).Outline().Disabled(busy).Clicked() {
				dir := filepath.Join(installerCacheBase(root, s), v)
				openError = ""
				if err := filepin.WithDir(dir, func() error { return procexec.OpenDirectory(dir) }); err != nil {
					openError = err.Error()
				}
			}
			verify := gui.Button(row.Key("verify"), "复核官方 SHA-256", gui.ButtonInline).Outline().Disabled(busy).Clicked()
			run := gui.Button(row.Key("run"), "复核并启动安装向导", gui.ButtonInline).Disabled(busy).Clicked()
			if verify || run {
				confirm = ""
				verifyPackage := func(ctx context.Context, launch func(string) error) error {
					rs, stale, err := client.Releases(s.Source.Owner, s.Source.Name)
					if err != nil {
						return err
					}
					if stale {
						return errors.New("官方发布源不可达")
					}
					return checkInstaller(ctx, root, s, v, installerCandidates(s, rs), launch)
				}
				wizardNote = ""
				if run {
					action.status = ""
					wizardNote = v + " · 正在复核安装包…"
					updates := make(chan wizardUpdate, 2)
					wizard = updates
					go monitorInstaller(verifyPackage, startInstallerWizard, func() error {
						_, err := detectInstalledDesktop(s, v)
						return err
					}, func(note string, final bool) {
						updates <- wizardUpdate{v + " · " + note, final}
						inv.Invalidate()
					})
				} else {
					action.start(inv.Invalidate, 5*time.Minute, func(ctx context.Context) (string, error) {
						if err := verifyPackage(ctx, nil); err != nil {
							return "", err
						}
						return v + " · 官方 SHA-256 复核通过", nil
					})
				}
			}
			if confirm == v {
				if gui.Button(row.Key("confirm"), "确认删除 "+v+" 的缓存", gui.ButtonInline).DestructiveOutline().Disabled(busy).Clicked() {
					confirm = ""
					action.start(inv.Invalidate, time.Minute, func(context.Context) (string, error) {
						if err := deleteInstaller(root, s, v); err != nil {
							return "", err
						}
						return v + " · 已删除缓存", nil
					})
				}
				if gui.Button(row.Key("keep"), "保留", gui.ButtonInline).Outline().Clicked() {
					confirm = ""
				}
			} else if gui.Button(row.Key("delete"), "删除缓存", gui.ButtonInline).Ghost().Disabled(busy).Clicked() {
				confirm = v
			}
		}
		if wizardNote != "" {
			ui.Wrap(c, wizardNote)
		}
		if action.status != "" {
			ui.Wrap(c, action.status+" "+action.value)
		}
		if download.done == nil {
			progress = nil
		}
		// 进版本管理标签首帧自动拉上游发布（公共规则：自动加载不演成功，
		// 失败/不可达仍如实显示 status）；拉过之后才出现「重新获取」。
		if list.status == "" && download.done == nil {
			loadList()
		}
		if list.status != "" && gui.Button(c.Key("list"), "重新获取安装包列表", gui.ButtonInline).Outline().Disabled(list.done != nil || download.done != nil).Clicked() {
			loadList()
		}
		if list.status != "" {
			ui.Wrap(c, list.status)
		}
		if list.status == "已完成" && len(list.value) == 0 {
			ui.Wrap(c, "没有匹配且提供官方 SHA-256 的 Windows 安装包。")
		}
		progress.View(c)
		if download.status != "" {
			ui.Wrap(c, cacheNote+" · "+download.status)
		}
		if download.done != nil && gui.Button(c.Key("cancel"), "取消下载", gui.ButtonInline).Outline().Clicked() {
			download.cancel()
		}
		if openError != "" {
			ui.Wrap(c, openError)
		}
		for _, r := range list.value {
			channel := "稳定版"
			if r.pre {
				channel = "预发布"
			}
			if gui.Button(c.Key(r.version), "下载 "+r.version+" · "+channel, gui.ButtonInline).Disabled(download.done != nil || action.done != nil).Clicked() {
				current := new(gui.DownloadProgress)
				progress = current
				cacheNote = r.asset.Name
				openError = ""
				download.start(inv.Invalidate, 15*time.Minute, func(ctx context.Context) (string, error) {
					return saveInstaller(ctx, client, root, s.ID, r, func(n, total int64) {
						if current.Report(n, total) {
							inv.Invalidate()
						}
					})
				})
			}
		}
	}
}
