package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
)

type nanaIdentity struct {
	Name      string `xml:"Name,attr"`
	Publisher string `xml:"Publisher,attr"`
	Version   string `xml:"Version,attr"`
	Arch      string `xml:"ProcessorArchitecture,attr"`
}

func (id nanaIdentity) valid(v string) bool {
	return id.Name == "40174MouriNaruto.NanaZip" && id.Publisher == "CN=E310A153-74A9-4D81-800B-857A8D58408A" && id.Version == v
}

func nanaEntry(r *zip.Reader, name string, max int64) ([]byte, error) {
	var entry *zip.File
	for _, f := range r.File {
		if strings.EqualFold(f.Name, name) {
			if entry != nil {
				return nil, fmt.Errorf("重复条目：%s", name)
			}
			entry = f
		}
	}
	if entry == nil || entry.UncompressedSize64 > uint64(max) {
		return nil, fmt.Errorf("缺少条目或过大：%s", name)
	}
	f, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, errors.New("超过读取上限")
	}
	return data, nil
}

func nanaInspect(path, v string) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer reader.Close()
	data, err := nanaEntry(&reader.Reader, "AppxMetadata/AppxBundleManifest.xml", 2<<20)
	if err != nil {
		return err
	}
	var b struct {
		XMLName  xml.Name     `xml:"Bundle"`
		ID       nanaIdentity `xml:"Identity"`
		Packages []struct {
			Type string `xml:"Type,attr"`
			Name string `xml:"FileName,attr"`
			Arch string `xml:"Architecture,attr"`
		} `xml:"Packages>Package"`
	}
	if err = xml.Unmarshal(data, &b); err != nil {
		return err
	}
	if !b.ID.valid(v) {
		return errors.New("NanaZip 外层包身份或版本不匹配")
	}
	arch := map[string]string{"amd64": "x64", "386": "x86", "arm64": "arm64"}[runtime.GOARCH]
	compatible := false
	for _, p := range b.Packages {
		if p.Type != "application" {
			continue
		}
		raw, err := nanaEntry(&reader.Reader, p.Name, 128<<20)
		if err != nil {
			return err
		}
		z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			return err
		}
		manifest, err := nanaEntry(z, "AppxManifest.xml", 2<<20)
		if err != nil {
			return err
		}
		var app struct {
			XMLName xml.Name     `xml:"Package"`
			ID      nanaIdentity `xml:"Identity"`
			Apps    []struct {
				ID string `xml:"Id,attr"`
			} `xml:"Applications>Application"`
		}
		if err = xml.Unmarshal(manifest, &app); err != nil {
			return err
		}
		if !app.ID.valid(v) || app.ID.Arch != p.Arch {
			return fmt.Errorf("内部包 %s 身份、版本或架构不符", p.Name)
		}
		found := false
		for _, a := range app.Apps {
			if a.ID == "NanaZip.Modern" {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s 缺少 NanaZip.Modern 入口", p.Name)
		}
		compatible = compatible || p.Arch == "neutral" || p.Arch == arch
	}
	if !compatible {
		return fmt.Errorf("没有匹配 %s 的 NanaZip 应用包", runtime.GOARCH)
	}
	return nil
}
