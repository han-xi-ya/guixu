package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// A release tag omits the zero revision printed by wsl.exe --version.
var wslProductNumber = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+(?:\.[0-9]+)?)$`)
var wslProductLine = regexp.MustCompile(`(?im)^[\t ]*WSL[\t ]*(?:version|版本)?[\t ]*[:：][\t ]*([^\s]+)[\t ]*\r?$`)

func wslNumber(s string) ([4]uint32, bool) {
	var v [4]uint32
	m := wslProductNumber.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i, part := range strings.Split(m[1], ".") {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return v, false
		}
		v[i] = uint32(n)
	}
	return v, true
}

func wslVersionReport(ctx context.Context, out string, probeErr error, fetch func(context.Context, int) ([]wslRelease, bool, error)) string {
	var local [4]uint32
	var known bool
	var lines []string
	switch {
	case errors.Is(probeErr, os.ErrNotExist):
		lines = append(lines, "本机：未找到 wsl.exe")
	case probeErr != nil:
		lines = append(lines, "本机版本检测失败："+probeErr.Error())
	default:
		if m := wslProductLine.FindStringSubmatch(out); m != nil {
			if local, known = wslNumber(m[1]); known {
				lines = append(lines, "本机 WSL："+m[1])
			}
		}
		if !known {
			lines = append(lines, "本机版本检测失败：未识别 WSL 产品版本")
		}
	}
	// GitHub returns newest publications first. Continue beyond page one if
	// needed; pagination in the download list does not change this comparison.
	var tags [2]string
	var fetchErr error
	for p := 1; ; p++ {
		rs, more, err := fetch(ctx, p)
		if err != nil {
			fetchErr = err
			break
		}
		for _, r := range rs {
			i := 0
			if r.Prerelease {
				i = 1
			}
			if !r.Draft && tags[i] == "" {
				tags[i] = r.Tag
			}
		}
		if !more || tags[0] != "" && tags[1] != "" {
			break
		}
	}
	for i, channel := range []string{"官方稳定版", "官方预览版"} {
		tag := tags[i]
		msg := tag
		switch v, ok := wslNumber(tag); {
		case tag == "" && fetchErr != nil:
			msg = "获取失败：" + fetchErr.Error()
		case tag == "":
			msg = "未发布"
		case !ok:
			msg += "（版本号无法比较）"
		case known:
			switch slices.Compare(local[:], v[:]) {
			case -1:
				msg += "（高于本机，可更新）"
			case 0:
				msg += "（与本机一致）"
			case 1:
				msg += "（低于本机）"
			}
		}
		lines = append(lines, fmt.Sprintf("%s：%s", channel, msg))
	}
	return strings.Join(lines, "\n")
}
