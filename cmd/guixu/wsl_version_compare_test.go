package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestWslVersionReport(t *testing.T) {
	offline := errors.New("offline")
	for _, tc := range []struct {
		name          string
		out           string
		probe, remote error
		want          []string
	}{
		{"numeric", "WSL 版本： 2.9.0.0\r\n内核版本：6.6.1", nil, nil, []string{"本机 WSL：2.9.0.0", "稳定版：2.9.0（与本机一致）", "预览版：2.10.0（高于本机，可更新）"}},
		{"ahead", "WSL version: 2.10.0.1", nil, nil, []string{"预览版：2.10.0（低于本机）"}},
		{"offline", "WSL version: 2.9.0", nil, offline, []string{"稳定版：获取失败：offline", "预览版：2.10.0（高于本机，可更新）"}},
		{"missing", "", os.ErrNotExist, nil, []string{"未找到 wsl.exe", "稳定版：2.9.0\n"}},
		{"denied", "", os.ErrPermission, nil, []string{"本机版本检测失败", "稳定版：2.9.0\n"}},
		{"not-product", "WSLg version: 1.2.3\nWSL kernel version: 6.6.1", nil, nil, []string{"未识别 WSL 产品版本", "稳定版：2.9.0\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := wslVersionReport(context.Background(), tc.out, tc.probe, func(_ context.Context, p int) ([]wslRelease, bool, error) {
				switch p {
				case 1:
					return []wslRelease{{Tag: "9.0.0", Draft: true}, {Tag: "2.10.0", Prerelease: true}}, true, nil
				case 2:
					return []wslRelease{{Tag: "2.9.0"}}, false, tc.remote
				default:
					t.Fatalf("unexpected page %d", p)
					return nil, false, nil
				}
			})
			for _, want := range tc.want {
				if !strings.Contains(report, want) {
					t.Errorf("missing %q in %q", want, report)
				}
			}
		})
	}
}

func TestWslVersionMissingPreview(t *testing.T) {
	report := wslVersionReport(context.Background(), "WSL version: 2.3.4", nil, func(context.Context, int) ([]wslRelease, bool, error) {
		return []wslRelease{{Tag: "future-format"}}, false, nil
	})
	if !strings.Contains(report, "稳定版：future-format（版本号无法比较）") || !strings.Contains(report, "预览版：未发布") {
		t.Fatal(report)
	}
}
