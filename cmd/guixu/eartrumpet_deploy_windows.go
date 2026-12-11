package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"guixu/internal/platform/windows/sysdir"
)

const earOfficialManifest = "https://install.eartrumpet.app/master/EarTrumpet.Package.appinstaller"

type earBundle struct {
	Name         string `xml:"Name,attr"`
	Version      string `xml:"Version,attr"`
	Publisher    string `xml:"Publisher,attr"`
	URI          string `xml:"Uri,attr"`
	Architecture string `xml:"ProcessorArchitecture,attr,omitempty"`
}
type earDeploymentManifest struct {
	XMLName      xml.Name    `xml:"http://schemas.microsoft.com/appx/appinstaller/2017/2 AppInstaller"`
	URI          string      `xml:"Uri,attr"`
	Version      string      `xml:"Version,attr"`
	Bundle       earBundle   `xml:"MainBundle"`
	Dependencies []earBundle `xml:"Dependencies>Package"`
}

// Emit only the installation instructions we actually validated. Do not relay
// extra packages, optional packages or changes to the update policy.
func earDeploymentXML(data []byte, expected string) ([]byte, error) {
	v, err := parseEarVersion(data)
	if err != nil {
		return nil, err
	}
	var m earDeploymentManifest
	if err = xml.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &m); err != nil {
		return nil, err
	}
	if v != expected || m.Version != expected || m.URI != earOfficialManifest || m.XMLName.Space != "http://schemas.microsoft.com/appx/appinstaller/2017/2" {
		return nil, errors.New("官方清单已变化或身份不符，请重新检查版本")
	}
	for _, d := range m.Dependencies {
		_, valid := nanaVersion(d.Version)
		if !valid || d.Name != "Microsoft.VCLibs.140.00.UWPDesktop" || d.Publisher != "CN=Microsoft Corporation, O=Microsoft Corporation, L=Redmond, S=Washington, C=US" || d.Architecture != "x86" || d.URI != "https://aka.ms/Microsoft.VCLibs.x86.14.00.Desktop.appx" {
			return nil, errors.New("清单含未识别的依赖，未部署")
		}
	}
	return xml.Marshal(m)
}

func earEligible(p windowsPackage, s packageSnapshot, target string) bool {
	t, ok := nanaVersion(target)
	if !ok || s.StoreVersion != "" {
		return false
	}
	if s.Version == "" {
		return s.Family == ""
	}
	l, ok := nanaVersion(s.Version)
	return ok && s.Family == p.family && l < t
}

func earDeploy(ctx context.Context, p windowsPackage, before packageSnapshot, target string, fetch func(context.Context, string) ([]byte, error), query func(context.Context, windowsPackage) (packageSnapshot, error), install func(context.Context, []byte) error) (string, error) {
	if !earEligible(p, before, target) {
		return "", errors.New("当前状态不允许安装或升级")
	}
	data, err := fetch(ctx, p.installURL)
	if err != nil {
		return "", err
	}
	manifest, err := earDeploymentXML(data, target)
	if err != nil {
		return "", err
	}
	now, err := query(ctx, p)
	if err != nil {
		return "", err
	}
	if now.Version != before.Version || !earEligible(p, now, target) {
		return "", errors.New("安装状态已变化，请重新检测")
	}
	commandErr := install(ctx, manifest)
	after, err := packageReadback(ctx, p, commandErr, query)
	if err != nil {
		return "", err
	}
	if after.Family != p.family || after.Version != target {
		return "", errors.New("未检测到确认的直装版本，请重新检测")
	}
	return "已安装官方直装版 " + target, nil
}

func earWindowsInstall(ctx context.Context, manifest []byte) error {
	dir, err := os.MkdirTemp("", "guixu-eartrumpet-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "EarTrumpet.appinstaller")
	if err = os.WriteFile(path, manifest, 0600); err != nil {
		return err
	}
	system, err := sysdir.System()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", `$ErrorActionPreference='Stop';[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);Add-AppxPackage -Path $env:GUIXU_EAR_MANIFEST -AppInstallerFile`)
	cmd.Env = append(os.Environ(), "GUIXU_EAR_MANIFEST="+path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Windows 部署失败：%w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
