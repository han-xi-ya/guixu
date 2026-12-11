// Package wifiprofiles enumerates profile names only. It never requests profile XML or keys.
package wifiprofiles

import (
	"golang.org/x/sys/windows"
	"sort"
	"syscall"
	"unsafe"
)

var wlan = windows.NewLazySystemDLL("wlanapi.dll")
var open = wlan.NewProc("WlanOpenHandle")
var closeHandle = wlan.NewProc("WlanCloseHandle")
var enumerate = wlan.NewProc("WlanEnumInterfaces")
var profiles = wlan.NewProc("WlanGetProfileList")
var query = wlan.NewProc("WlanQueryInterface")
var free = wlan.NewProc("WlanFreeMemory")

type iface struct {
	GUID        windows.GUID
	Description [256]uint16
	State       uint32
}
type profile struct {
	Name  [256]uint16
	Flags uint32
}
type ifaceList struct {
	Count, Index uint32
	First        iface
}
type profileList struct {
	Count, Index uint32
	First        profile
}

type Network struct {
	Name            string
	Adapter         string
	GUID            windows.GUID
	Connected       bool
	ConnectionError string
}

func Networks() ([]Network, error) {
	for _, p := range []*windows.LazyProc{open, closeHandle, enumerate, profiles, query, free} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	var handle uintptr
	var negotiated uint32
	if r, _, _ := open.Call(2, 0, uintptr(unsafe.Pointer(&negotiated)), uintptr(unsafe.Pointer(&handle))); r != 0 {
		return nil, syscall.Errno(r)
	}
	defer closeHandle.Call(handle, 0)
	var interfaces *ifaceList
	if r, _, _ := enumerate.Call(handle, 0, uintptr(unsafe.Pointer(&interfaces))); r != 0 {
		return nil, syscall.Errno(r)
	}
	defer free.Call(uintptr(unsafe.Pointer(interfaces)))
	var names []Network
	for i := range unsafe.Slice(&interfaces.First, interfaces.Count) {
		adapter := &unsafe.Slice(&interfaces.First, interfaces.Count)[i]
		var active string
		var connectionError string
		if adapter.State == 1 { // wlan_interface_state_connected
			// WLAN_CONNECTION_ATTRIBUTES starts with state, connection mode and profile name.
			var info *struct {
				State, Mode uint32
				Name        [256]uint16
			}
			var size uint32
			if r, _, _ := query.Call(handle, uintptr(unsafe.Pointer(&adapter.GUID)), 7 /* current_connection */, 0, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&info)), 0); r == 0 && info != nil {
				if uintptr(size) >= unsafe.Sizeof(*info) {
					active = windows.UTF16ToString(info.Name[:])
				}
				free.Call(uintptr(unsafe.Pointer(info)))
			} else if r != 0 {
				connectionError = syscall.Errno(r).Error()
			}
		}
		var list *profileList
		if r, _, _ := profiles.Call(handle, uintptr(unsafe.Pointer(&adapter.GUID)), 0, uintptr(unsafe.Pointer(&list))); r != 0 {
			return nil, syscall.Errno(r)
		}
		for _, p := range unsafe.Slice(&list.First, list.Count) {
			name := windows.UTF16ToString(p.Name[:])
			names = append(names, Network{Name: name, Adapter: windows.UTF16ToString(adapter.Description[:]), GUID: adapter.GUID, Connected: name != "" && name == active, ConnectionError: connectionError})
		}
		free.Call(uintptr(unsafe.Pointer(list)))
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i].Connected != names[j].Connected {
			return names[i].Connected
		}
		if names[i].Name == names[j].Name {
			return names[i].Adapter < names[j].Adapter
		}
		return names[i].Name < names[j].Name
	})
	return names, nil
}
