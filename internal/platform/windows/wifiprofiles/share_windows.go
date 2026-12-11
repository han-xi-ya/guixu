package wifiprofiles

import (
	"encoding/xml"
	"errors"
	"golang.org/x/sys/windows"
	"syscall"
	"unsafe"
)

type Share struct {
	SSID, Security, Password string
	Hidden                   bool
}

// ReadShare requests a single named profile from Windows, subject to its access checks.
func ReadShare(n Network) (Share, error) {
	var h uintptr
	var ver uint32
	r, _, _ := open.Call(2, 0, uintptr(unsafe.Pointer(&ver)), uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		return Share{}, syscall.Errno(r)
	}
	defer closeHandle.Call(h, 0)
	name, err := windows.UTF16PtrFromString(n.Name)
	if err != nil {
		return Share{}, err
	}
	var data *uint16
	flags, access := uint32(4), uint32(0)
	r, _, _ = wlan.NewProc("WlanGetProfile").Call(h, uintptr(unsafe.Pointer(&n.GUID)), uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&access)))
	if r != 0 {
		return Share{}, syscall.Errno(r)
	}
	defer free.Call(uintptr(unsafe.Pointer(data)))
	return parseShare(windows.UTF16PtrToString(data))
}

func parseShare(doc string) (Share, error) {
	var p struct {
		SSID      string `xml:"SSIDConfig>SSID>name"`
		Hidden    bool   `xml:"SSIDConfig>nonBroadcast"`
		Auth      string `xml:"MSM>security>authEncryption>authentication"`
		Cipher    string `xml:"MSM>security>authEncryption>encryption"`
		Key       string `xml:"MSM>security>sharedKey>keyMaterial"`
		Protected bool   `xml:"MSM>security>sharedKey>protected"`
	}
	if err := xml.Unmarshal([]byte(doc), &p); err != nil {
		return Share{}, errors.New("无法解析无线网络配置")
	}
	s := Share{SSID: p.SSID, Hidden: p.Hidden}
	if s.SSID == "" {
		return Share{}, errors.New("网络配置没有可分享的 SSID")
	}
	switch {
	case p.Auth == "open" && p.Cipher == "none":
		s.Security = "nopass"
		return s, nil
	case p.Cipher == "WEP":
		s.Security = "WEP"
	case p.Auth == "WPAPSK" || p.Auth == "WPA2PSK":
		s.Security = "WPA"
	case p.Auth == "WPA3SAE":
		s.Security = "SAE"
	default:
		return Share{}, errors.New("此认证方式不支持共享密码")
	}
	if p.Protected || p.Key == "" {
		return Share{}, errors.New("Windows 未授权读取该网络的密码")
	}
	s.Password = p.Key
	return s, nil
}
