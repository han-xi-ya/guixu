package standalone

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"guixu/internal/artifact"
)

const (
	claudeReleaseBase = "https://storage.googleapis.com/claude-code-dist-86c565f3-f756-42ad-8dfa-d59b1c096819/claude-code-releases"
	codexLatestURL    = "https://api.github.com/repos/openai/codex/releases/latest"
	codexDownloadBase = "https://github.com/openai/codex/releases/download/"
	ompBuildBase      = "https://build.stencil.so"
	ompDownloadBase   = "https://dl.stencil.so/builds/omp/"
	ompVersionFloor   = "19.6.1"

	maxMetadataBytes  = 64 << 10
	maxCodexJSONBytes = 1 << 20
	maxSignatureBytes = 1024
	maxReleaseBytes   = 1 << 30
)

// Stencil Labs' RSA release key and signing context, from the official
// can1357/oh-my-pi scripts/install.ps1 and coding-agent/src/cli/build-manifest.ts.
const stencilReleaseModulus = "2TicY6aI2WCeyXRkWzQiGpiMU4R7kFR0bF2oj1zlZaG8zlftHHxmlAuJix+AUsalrkBKrJhmsjI3nr1c9aWbvVhDJsiSh7z9u3BEoiGjgqFOp9XwkcCjKeG8MkkoMlWXLEsAk0XqeI3U+7j1CU+0nKabtTHUM1yF/gh2MAOW1p/4Gi1JH+GaB+RR6u0WfxRDxvdNNlgeZ6GW/xGDn/9NeEzFcf6ZH40E4NYrlxDsQrxJvX3Q6pwA47MH1k0cbzOMWp5JK/UC6wDDPtZoCgkSKM3+qMdfOJS5J0CoALTRm4caW5iecqPB/CA+aTY+MM9iRGvcWbWndcUZnMr9Ux+1K94E5/tVkTnCsPUwaYHEpB2tsXjfqLldV4XTeEzI1RXt0xf7cgdmDOyvze49ub6QDpC9u9oPwOa+sAeydeYpBuFPC9PL53xMtmrsfYCTo0OgJJaDdNxM1tLPf4BPxGoQc6riTAkyoC9llu8ohDNiAp5oZsvM+cAk/3QK/ZsLUD97"
const stencilManifestContext = "stencil.build-manifest.v1\n"

var stencilBuildID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{7,40}$`)

func resolveRelease(ctx context.Context, client *http.Client, tool Tool, arch string) (Release, error) {
	var claudeArch, codexArch, ompArch string
	switch arch {
	case "amd64":
		claudeArch, codexArch, ompArch = "x64", "x86_64", "x86_64"
	case "arm64":
		claudeArch, codexArch, ompArch = "arm64", "aarch64", "arm64"
	default:
		return Release{}, fmt.Errorf("不支持 Windows 架构 %q", arch)
	}

	if client == nil {
		client = http.DefaultClient
	}
	metadata := *client
	// The metadata endpoints are pinned; they must not redirect. Asset fetches
	// have a separate redirect policy (GitHub serves files via its CDN).
	metadata.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	switch tool.ID {
	case "claude":
		return resolveClaudeRelease(ctx, &metadata, "win32-"+claudeArch)
	case "codex":
		return resolveCodexRelease(ctx, &metadata, codexArch)
	case "omp":
		return resolveOmpRelease(ctx, &metadata, ompArch, "omp-windows-"+claudeArch+".exe")
	default:
		return Release{}, fmt.Errorf("不支持独立版工具 %q", tool.ID)
	}
}

func releaseMetadata(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "guixu-host")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("读取发布元数据 %s：HTTP %d", url, resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("发布元数据 %s 超过 %d 字节", url, limit)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取发布元数据 %s：%w", url, err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("发布元数据 %s 超过 %d 字节", url, limit)
	}
	return body, nil
}

func releaseJSON(ctx context.Context, client *http.Client, url string, limit int64, dst any) error {
	data, err := releaseMetadata(ctx, client, url, limit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("解析发布元数据 %s：%w", url, err)
	}
	return nil
}

func checkedRelease(version string, asset artifact.Asset) (Release, error) {
	if asset.Size <= 0 || asset.Size > maxReleaseBytes {
		return Release{}, fmt.Errorf("发布文件 %s 的大小无效", asset.Name)
	}
	digest, err := artifact.AssetDigest(asset)
	if err != nil {
		return Release{}, fmt.Errorf("发布文件 %s 没有有效的官方 SHA-256：%w", asset.Name, err)
	}
	asset.Digest = "sha256:" + digest
	return Release{Version: version, Asset: asset}, nil
}

func resolveClaudeRelease(ctx context.Context, client *http.Client, platform string) (Release, error) {
	latest, err := releaseMetadata(ctx, client, claudeReleaseBase+"/latest", 64)
	if err != nil {
		return Release{}, err
	}
	version := strings.TrimSpace(string(latest))
	if !numericVersion.MatchString(version) {
		return Release{}, fmt.Errorf("Claude Code 返回无效的版本")
	}
	base := claudeReleaseBase + "/" + version + "/"
	var manifest struct {
		Version   string `json:"version"`
		Platforms map[string]struct {
			Binary   string `json:"binary"`
			Checksum string `json:"checksum"`
			Size     int64  `json:"size"`
		} `json:"platforms"`
	}
	if err := releaseJSON(ctx, client, base+"manifest.json", maxMetadataBytes, &manifest); err != nil {
		return Release{}, err
	}
	const name = "claude.exe"
	p := manifest.Platforms[platform]
	if manifest.Version != version || p.Binary != name {
		return Release{}, fmt.Errorf("Claude Code 的清单不匹配版本 %s 或平台 %s", version, platform)
	}
	return checkedRelease(version, artifact.Asset{Name: name, Size: p.Size, Digest: "sha256:" + p.Checksum, URL: base + platform + "/" + name})
}

func resolveCodexRelease(ctx context.Context, client *http.Client, arch string) (Release, error) {
	var latest struct {
		Tag        string           `json:"tag_name"`
		Draft      *bool            `json:"draft"`
		Prerelease *bool            `json:"prerelease"`
		Assets     []artifact.Asset `json:"assets"`
	}
	if err := releaseJSON(ctx, client, codexLatestURL, maxCodexJSONBytes, &latest); err != nil {
		return Release{}, err
	}
	version, ok := strings.CutPrefix(latest.Tag, "rust-v")
	if !ok || !numericVersion.MatchString(version) || latest.Draft == nil || *latest.Draft || latest.Prerelease == nil || *latest.Prerelease {
		return Release{}, fmt.Errorf("Codex 没有有效的正式发布版本")
	}
	name := "codex-package-" + arch + "-pc-windows-msvc.tar.gz"
	var selected artifact.Asset
	for _, asset := range latest.Assets {
		if asset.Name != name {
			continue
		}
		if selected.Name != "" || asset.URL != codexDownloadBase+latest.Tag+"/"+name {
			return Release{}, fmt.Errorf("Codex 发布文件 %s 的来源不匹配或重复出现", name)
		}
		selected = asset
	}
	if selected.Name == "" {
		return Release{}, fmt.Errorf("Codex 发布未包含 %s", name)
	}
	return checkedRelease(version, selected)
}

func resolveOmpRelease(ctx context.Context, client *http.Client, arch, name string) (Release, error) {
	target := "windows-" + arch
	latestURL := ompBuildBase + "/api/products/omp/latest/" + target + "?channel=stable"
	var latest struct {
		Build struct {
			ID      string `json:"id"`
			Product string `json:"product"`
			Channel string `json:"channel"`
			Version string `json:"version"`
		} `json:"build"`
		File struct {
			Name     string `json:"name"`
			Platform string `json:"platform"`
			Arch     string `json:"arch"`
		} `json:"file"`
		Download string `json:"download"`
	}
	if err := releaseJSON(ctx, client, latestURL, maxMetadataBytes, &latest); err != nil {
		return Release{}, err
	}
	build := latest.Build
	if !numericVersion.MatchString(build.Version) || compareVersions(build.Version, ompVersionFloor) < 0 {
		return Release{}, fmt.Errorf("Oh My Pi 返回无效版本或版本早于 %s", ompVersionFloor)
	}
	if build.Product != "omp" || build.Channel != "stable" || latest.File.Name != name || latest.File.Platform != "windows" || latest.File.Arch != arch ||
		!stencilBuildID.MatchString(build.ID) || latest.Download != ompDownloadBase+build.ID+"/"+name {
		return Release{}, fmt.Errorf("Oh My Pi 的发布文件不匹配平台 %s 或官方来源", target)
	}

	manifestURL := ompBuildBase + "/web/omp/" + build.Version + "/omp-build-manifest.txt"
	manifest, err := releaseMetadata(ctx, client, manifestURL, maxMetadataBytes)
	if err != nil {
		return Release{}, err
	}
	signature, err := releaseMetadata(ctx, client, manifestURL+".sig", maxSignatureBytes)
	if err != nil {
		return Release{}, err
	}
	modulus, err := base64.StdEncoding.DecodeString(stencilReleaseModulus)
	if err != nil {
		return Release{}, fmt.Errorf("无法读取 Stencil Labs 发布公钥：%w", err)
	}
	key := rsa.PublicKey{N: new(big.Int).SetBytes(modulus), E: 65537}
	asset, err := verifyOmpManifest(&key, manifest, signature, build.Version, target, name)
	if err != nil {
		return Release{}, err
	}
	// Only the signed manifest supplies the size and digest; the API locates the file.
	asset.URL = latest.Download
	return checkedRelease(build.Version, asset)
}

func verifyOmpManifest(key *rsa.PublicKey, manifest, signature []byte, version, target, name string) (artifact.Asset, error) {
	hash := sha256.New()
	_, _ = io.WriteString(hash, stencilManifestContext)
	_, _ = hash.Write(manifest)
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, hash.Sum(nil), signature); err != nil {
		return artifact.Asset{}, fmt.Errorf("Oh My Pi 发布清单的 Stencil Labs 签名无效：%w", err)
	}

	text, ok := strings.CutSuffix(string(manifest), "\n")
	if !ok {
		return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单缺少行终止符")
	}
	var product, foundVersion, channel string
	var selected artifact.Asset
	for line := range strings.SplitSeq(text, "\n") {
		for i := range len(line) {
			if line[i] < ' ' || line[i] > '~' {
				return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单不是可打印的 ASCII")
			}
		}
		fields := strings.Split(line, " ")
		if slices.Contains(fields, "") {
			return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单含有空行或空字段")
		}
		var singleton *string
		switch fields[0] {
		case "product":
			singleton = &product
		case "version":
			singleton = &foundVersion
		case "channel":
			singleton = &channel
		case "file":
			if len(fields) != 5 {
				return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单的文件记录无效")
			}
			if fields[4] != name {
				continue
			}
			size, err := strconv.ParseInt(fields[2], 10, 64)
			if fields[3] != target || selected.Name != "" || err != nil || strconv.FormatInt(size, 10) != fields[2] || fields[1] != strings.ToLower(fields[1]) {
				return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单中 %s 的平台、大小或摘要无效，或文件重复出现", name)
			}
			selected = artifact.Asset{Name: name, Size: size, Digest: "sha256:" + fields[1]}
		}
		if singleton != nil {
			if len(fields) != 2 || *singleton != "" {
				return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单的 %s 字段无效或重复出现", fields[0])
			}
			*singleton = fields[1]
		}
	}
	if product != "omp" || foundVersion != version || channel != "stable" || selected.Name == "" {
		return artifact.Asset{}, fmt.Errorf("Oh My Pi 签名清单不匹配正式版本 %s 或文件 %s", version, name)
	}
	return selected, nil
}
