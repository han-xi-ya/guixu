// Package lanneighbor provides interface-bound IPv4 neighbour discovery.
package lanneighbor

import (
	"net"
	"net/netip"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Address struct {
	Name string
	LUID uint64
	IP   netip.Addr
	Bits int
}

// Addresses enumerates preferred IPv4 addresses on active Ethernet and Wi-Fi links.
func Addresses() ([]Address, error) {
	size := uint32(15000)
	var buf []byte
	for {
		buf = make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_INET, 0, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == windows.ERROR_BUFFER_OVERFLOW && size > uint32(len(buf)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	var links []Address
	for a := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])); a != nil; a = a.Next {
		if a.OperStatus != 1 || (a.IfType != 6 && a.IfType != 71) || a.Luid == 0 {
			continue
		}
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if u.DadState != 4 || u.Address.Sockaddr == nil {
				continue
			}
			ip, ok := netip.AddrFromSlice(u.Address.IP())
			if !ok {
				continue
			}
			ip = ip.Unmap()
			if ip.Is4() && ip.IsPrivate() {
				links = append(links, Address{windows.UTF16PtrToString(a.FriendlyName), a.Luid, ip, int(u.OnLinkPrefixLength)})
			}
		}
	}
	runtime.KeepAlive(buf)
	return links, nil
}

// Windows SDK MIB_IPNET_ROW2, including SOCKADDR_INET union and alignment.
type neighbor struct {
	family, port                    uint16
	addr                            [4]byte
	_                               [24]byte
	luid                            uint64
	index                           uint32
	physical                        [32]byte
	length, state, flags, reachable uint32
	_                               uint32
}

var resolve = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("ResolveIpNetEntry2")

// MAC resolves a private IPv4 neighbour at link layer on the specified adapter.
func MAC(luid uint64, ip netip.Addr) string {
	if luid == 0 || !ip.Is4() || !ip.IsPrivate() {
		return ""
	}
	row := neighbor{family: windows.AF_INET, luid: luid, addr: ip.As4()}
	status, _, _ := resolve.Call(uintptr(unsafe.Pointer(&row)), 0)
	if status != 0 || row.length != 6 {
		return ""
	}
	return net.HardwareAddr(row.physical[:6]).String()
}
