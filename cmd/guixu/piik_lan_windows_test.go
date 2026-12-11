package main

import (
	"net/netip"
	"testing"
)

func link(name, ip string) lanLink {
	return lanLink{name: name, local: netip.MustParseAddr(ip)}
}

// piikLANAddress 的规则：单口不干涉；唯一真实口替 Piik 选；多真口/全虚拟如实报错。
func TestPiikLANAddress(t *testing.T) {
	realWiFi := link("Wi-Fi", "192.168.1.31")
	realEth := link("以太网", "10.0.0.5")
	wsl := link("vEthernet (WSL (Hyper-V firewall))", "172.27.224.1")
	tap := link("TAP-Windows Adapter V9", "10.8.0.6")

	t.Run("单口：不干涉", func(t *testing.T) {
		got, err := piikLANAddress([]lanLink{realWiFi})
		if err != nil || got != "" {
			t.Fatalf("单口不该带参数，得 got=%q err=%v", got, err)
		}
	})
	t.Run("空口：不干涉", func(t *testing.T) {
		got, err := piikLANAddress(nil)
		if err != nil || got != "" {
			t.Fatalf("无口不该由归墟报错（交 Piik 自己说），得 got=%q err=%v", got, err)
		}
	})
	t.Run("真口+虚拟：选真口", func(t *testing.T) {
		for _, links := range [][]lanLink{{wsl, realWiFi}, {realWiFi, wsl, tap}} {
			got, err := piikLANAddress(links)
			if err != nil || got != "192.168.1.31" {
				t.Fatalf("该选真实网卡，得 got=%q err=%v", got, err)
			}
		}
	})
	t.Run("多张真口：如实报错不猜", func(t *testing.T) {
		got, err := piikLANAddress([]lanLink{realWiFi, realEth})
		if err == nil || got != "" {
			t.Fatalf("多张真网卡必须报错，得 got=%q err=%v", got, err)
		}
	})
	t.Run("全虚拟：如实报错", func(t *testing.T) {
		got, err := piikLANAddress([]lanLink{wsl, tap})
		if err == nil || got != "" {
			t.Fatalf("全虚拟口必须报错，得 got=%q err=%v", got, err)
		}
	})
}
