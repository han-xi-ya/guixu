package selfupdate

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"guixu/internal/artifact"
	"guixu/internal/ui"
)

// fakeSource 是不触网的发布源假件。
type fakeSource struct {
	rels []artifact.Release
	err  error
}

func (f *fakeSource) Releases(owner, repo string) ([]artifact.Release, bool, error) {
	if f.err != nil {
		return nil, false, f.err
	}
	return f.rels, false, nil
}

// exeRelease 造一条带指定资产的发布（digest 缺省给一个占位十六进制串）。
func exeRelease(tag string, draft bool, names ...string) artifact.Release {
	r := artifact.Release{TagName: tag, Draft: draft}
	for _, n := range names {
		r.Assets = append(r.Assets, artifact.Asset{
			Name:   n,
			Size:   10,
			Digest: "sha256:" + strings.Repeat("a", 64),
			URL:    "https://example.invalid/" + n,
		})
	}
	return r
}

const winExe = "guixu-v9.9.9-windows-x64.exe"

// outcomeOf 从 Plan 的错误里取六档档位（非 OutcomeError 一律 nil，方便表驱动）。
func outcomeOf(t *testing.T, err error) ui.UpdateOutcome {
	t.Helper()
	var oe *OutcomeError
	if !errors.As(err, &oe) {
		t.Fatalf("错误没带六档档位：%v", err)
	}
	return oe.Outcome
}

func TestPlanSixTierAlignment(t *testing.T) {
	cases := []struct {
		name    string
		src     *fakeSource
		current string
		want    ui.UpdateOutcome
	}{
		{"仅草稿跳过", &fakeSource{rels: []artifact.Release{exeRelease("v9.9.9", true, winExe)}}, "0.1.0", ui.UpdateEmptyRelease},
		{"空发布", &fakeSource{}, "0.1.0", ui.UpdateEmptyRelease},
		{"无适用资产", &fakeSource{rels: []artifact.Release{exeRelease("v9.9.9", false, "guixu-v9.9.9-source.zip")}}, "0.1.0", ui.UpdateNoSelfPackage},
		{"比不了", &fakeSource{rels: []artifact.Release{exeRelease("v9.9.9", false, winExe)}}, "dev", ui.UpdateUncomparable},
		{"已是最新", &fakeSource{rels: []artifact.Release{exeRelease("v0.1.0", false, "guixu-v0.1.0-windows-x64.exe")}}, "0.1.0", ui.UpdateUpToDate},
		{"远端坏了", &fakeSource{err: errors.New("连不上")}, "0.1.0", ui.UpdateUnreachable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := BuildPlan(tc.src, "han-xi-ya", "guixu", tc.current)
			if err == nil {
				t.Fatal("该报错的档位返回了成功")
			}
			if got := outcomeOf(t, err); got != tc.want {
				t.Errorf("档位=%v 期望 %v（err=%v）", got, tc.want, err)
			}
		})
	}
}

// 平台闸：非 windows/amd64 上"有新版"也不给计划（如实落进无适用包档）。
func TestPlanAvailable(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		src := &fakeSource{rels: []artifact.Release{exeRelease("v9.9.9", false, winExe)}}
		_, err := BuildPlan(src, "han-xi-ya", "guixu", "0.1.0")
		if outcomeOf(t, err) != ui.UpdateNoSelfPackage {
			t.Fatalf("非本机平台不该出计划：%v", err)
		}
		return
	}
	src := &fakeSource{rels: []artifact.Release{
		exeRelease("v9.9.9", true, winExe), // 草稿必须被跳过
		exeRelease("v9.9.8", false, "guixu-v9.9.8-windows-x64.exe"),
	}}
	p, err := BuildPlan(src, "han-xi-ya", "guixu", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != "v9.9.8" || p.AssetName != "guixu-v9.9.8-windows-x64.exe" {
		t.Errorf("计划指错了版本/资产：%+v", p)
	}
	if p.Size != 10 || p.Digest != strings.Repeat("a", 64) {
		t.Errorf("计划没把上游声明的字节数与剥前缀摘要带上：%+v", p)
	}
	// 计划必须携带资产本体（下载入口与镜像兜底都在它身上）。
	if p.Asset.URL == "" {
		t.Error("计划没带资产下载入口")
	}
}

// 无官方摘要 = 没有可信声明，配不进下载环节（红线：无摘要不落位）。
func TestPlanRequiresDigest(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("本机平台判的是无适用包档，到不了摘要闸")
	}
	r := exeRelease("v9.9.9", false, winExe)
	r.Assets[0].Digest = ""
	src := &fakeSource{rels: []artifact.Release{r}}
	_, err := BuildPlan(src, "han-xi-ya", "guixu", "0.1.0")
	if err == nil {
		t.Fatal("没摘要还出了计划")
	}
	if !strings.Contains(err.Error(), "摘要") {
		t.Errorf("错误没说清卡在摘要闸：%v", err)
	}
	var oe *OutcomeError
	if errors.As(err, &oe) {
		t.Error("摘要闸不是六档之一，不该装进 OutcomeError（检查按钮会说成档位话术）")
	}
}

func TestClassifyDetailKeepsVersions(t *testing.T) {
	outcome, detail := Classify([]artifact.Release{exeRelease("v9.9.9", false, winExe)}, "0.1.0")
	if outcome != ui.UpdateAvailable || runtime.GOOS != "windows" {
		return // 非本机平台落无适用包档，本判据只校 windows 路径的详情
	}
	if !strings.Contains(detail, "v9.9.9") || !strings.Contains(detail, "0.1.0") {
		t.Errorf("详情没把新旧版本号都说出来：%q", detail)
	}
}

func TestOldPathAndCleanup(t *testing.T) {
	dir := t.TempDir()
	if got := OldPath("C:\\x\\guixu.exe"); got != "C:\\x\\guixu.exe.old" {
		t.Errorf("暂存名口径不对：%s", got)
	}
	stale := dir + "\\guixu.exe.old"
	if err := os.WriteFile(stale, []byte("旧残留"), 0o644); err != nil {
		t.Fatal(err)
	}
	Cleanup(dir + "\\guixu.exe")
	if _, err := os.Stat(stale); err == nil {
		t.Error("Cleanup 没删掉残留暂存")
	}
	Cleanup(dir + "\\guixu.exe") // 没了再清：静默，不报错
	Cleanup("")                  // 空路径：静默跳过
}
