package main

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// Inspection is separate from deployment: only the inert bundle is downloaded.
func inspectEarOfficial(ctx context.Context, data []byte, version, dir string) error {
	clean, err := earDeploymentXML(data, version)
	if err != nil {
		return err
	}
	var manifest earDeploymentManifest
	if err = xml.Unmarshal(clean, &manifest); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifest.Bundle.URI, nil)
	if err != nil {
		return err
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("官方安装包 HTTP %d", resp.StatusCode)
	}
	const limit = 128 << 20
	if resp.ContentLength > limit {
		return fmt.Errorf("官方安装包超过 128 MiB")
	}
	path := filepath.Join(dir, "EarTrumpet.appxbundle")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	if n == 0 || n > limit || (resp.ContentLength >= 0 && resp.ContentLength != n) {
		return fmt.Errorf("安装包长度异常：%d", n)
	}
	z, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer z.Close()
	b, err := nanaEntry(&z.Reader, "AppxMetadata/AppxBundleManifest.xml", 2<<20)
	if err != nil {
		return err
	}
	var bundle struct {
		XMLName xml.Name  `xml:"Bundle"`
		ID      earBundle `xml:"Identity"`
	}
	if err = xml.Unmarshal(b, &bundle); err != nil {
		return err
	}
	if bundle.ID.Name != manifest.Bundle.Name || bundle.ID.Publisher != manifest.Bundle.Publisher || bundle.ID.Version != version {
		return fmt.Errorf("下载包身份与官方清单不符")
	}
	return verifyEarSignature(ctx, path, manifest.Bundle.Publisher)
}

func verifyEarSignature(ctx context.Context, path, publisher string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	const script = `$ErrorActionPreference='Stop';$s=Get-AuthenticodeSignature -LiteralPath $env:GUIXU_CHECK_FILE;if($s.Status -ne 'Valid' -or $s.SignerCertificate.Subject -ne $env:GUIXU_CHECK_SUBJECT){throw ("Signature verification failed: "+$s.Status+"; subject: "+$s.SignerCertificate.Subject)}`
	cmd := exec.CommandContext(ctx, filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(cmd.Environ(), "GUIXU_CHECK_FILE="+path, "GUIXU_CHECK_SUBJECT="+publisher)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Authenticode: %w: %s", err, out)
	}
	return nil
}

func TestEarInspectRejectsUnsignedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsigned.appxbundle")
	if err := os.WriteFile(path, []byte("unsigned"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyEarSignature(context.Background(), path, "untrusted"); err == nil {
		t.Fatal("accepted unsigned file")
	}
}
