package ipinfo

import (
	"context"
	"errors"
	"net/netip"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

func VisitAdapters(visit func(name string, addresses, gateways, dns []string)) error {
	size := uint32(15000)
	for {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return err
		}

		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp || a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK {
				continue
			}
			var addresses, gateways, dns []string
			add := func(to *[]string, s windows.SocketAddress) {
				if s.Sockaddr == nil {
					return
				}
				if addr, ok := netip.AddrFromSlice(s.IP()); ok {
					addr = addr.Unmap()
					if addr.Is6() && addr.IsLinkLocalUnicast() {
						addr = addr.WithZone(strconv.FormatUint(uint64(a.Ipv6IfIndex), 10))
					}
					*to = append(*to, addr.String())
				}
			}
			for p := a.FirstUnicastAddress; p != nil; p = p.Next {
				add(&addresses, p.Address)
			}
			for p := a.FirstGatewayAddress; p != nil; p = p.Next {
				add(&gateways, p.Address)
			}
			for p := a.FirstDnsServerAddress; p != nil; p = p.Next {
				add(&dns, p.Address)
			}
			visit(windows.UTF16PtrToString(a.FriendlyName), addresses, gateways, dns)
		}
		return nil
	}
}

func DiagnosticArgs(trace bool, target string, n int) (string, []string, error) {
	target = strings.TrimSpace(target)
	if addr, err := netip.ParseAddr(target); err != nil {
		host := strings.TrimSuffix(target, ".")
		if len(host) > 253 {
			return "", nil, errors.New("域名过长")
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' || strings.Trim(label, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-") != "" {
				return "", nil, errors.New("请输入单个 IP 地址或域名")
			}
		}
	} else if zone := addr.Zone(); zone != "" && strings.Trim(zone, "0123456789") != "" {
		return "", nil, errors.New("IPv6 区域须为数字接口索引")
	}
	if trace && (n == 15 || n == 20 || n == 30) {
		return "tracert.exe", []string{"-d", "-h", strconv.Itoa(n), "-w", "1000", target}, nil
	}
	if !trace && (n == 4 || n == 8 || n == 16) {
		return "ping.exe", []string{"-n", strconv.Itoa(n), "-w", "1000", target}, nil
	}
	return "", nil, errors.New("无效的探测次数或跳数")
}

func Diagnostic(ctx context.Context, trace bool, target string, n int) (string, error) {
	name, args, err := DiagnosticArgs(trace, target, n)
	if err != nil {
		return "", err
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, filepath.Join(dir, name), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	data, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	var output string
	if utf8.Valid(data) {
		output = string(data)
	} else {
		wide := make([]uint16, len(data))
		n, e := windows.MultiByteToWideChar(1, 0, &data[0], int32(len(data)), &wide[0], int32(len(wide)))
		if e != nil {
			return "", e
		}
		output = windows.UTF16ToString(wide[:n])
	}
	return output, err
}
