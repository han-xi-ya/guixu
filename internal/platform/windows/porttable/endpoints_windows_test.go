//go:build windows

package porttable

import (
	"encoding/binary"
	"net/netip"
	"strings"
	"testing"
)

// 行布局复刻 Win32 MIB 表实测口径（行内端口大端、pid/state 小端）：
// 测试直接手拼字节，断言解析器读的位置对得上，而不是自证。

func tcp4Row(state uint32, local, remote netip.AddrPort, pid uint32) []byte {
	row := make([]byte, 24)
	binary.LittleEndian.PutUint32(row[0:], state)
	copy(row[4:8], local.Addr().AsSlice())
	binary.BigEndian.PutUint16(row[8:10], local.Port())
	copy(row[12:16], remote.Addr().AsSlice())
	binary.BigEndian.PutUint16(row[16:18], remote.Port())
	binary.LittleEndian.PutUint32(row[20:24], pid)
	return row
}

func tcp6Row(local, remote netip.AddrPort, state, pid uint32) []byte {
	row := make([]byte, 56) // scope 恒 0：带 zone 的地址在 GUI 侧另有口径，这里只锁行距
	copy(row[0:16], local.Addr().AsSlice())
	binary.BigEndian.PutUint16(row[20:22], local.Port())
	copy(row[24:40], remote.Addr().AsSlice())
	binary.BigEndian.PutUint16(row[44:46], remote.Port())
	binary.LittleEndian.PutUint32(row[48:52], state)
	binary.LittleEndian.PutUint32(row[52:56], pid)
	return row
}

func udp4Row(local netip.Addr, port uint16, pid uint32) []byte {
	row := make([]byte, 12)
	copy(row[0:4], local.AsSlice())
	binary.BigEndian.PutUint16(row[4:6], port)
	binary.LittleEndian.PutUint32(row[8:12], pid)
	return row
}

func udp6Row(local netip.Addr, port uint16, pid uint32) []byte {
	row := make([]byte, 28)
	copy(row[0:16], local.AsSlice())
	binary.BigEndian.PutUint16(row[20:22], port)
	binary.LittleEndian.PutUint32(row[24:28], pid)
	return row
}

func table(count uint32, rows ...[]byte) []byte {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, count)
	for _, r := range rows {
		buf = append(buf, r...)
	}
	return buf
}

func TestParseTCP(t *testing.T) {
	established := tcp4Row(5, netip.MustParseAddrPort("192.168.1.10:52123"), netip.MustParseAddrPort("93.184.216.34:443"), 4321)
	listen := tcp4Row(2, netip.MustParseAddrPort("0.0.0.0:8443"), netip.MustParseAddrPort("0.0.0.0:0"), 777)
	v6 := tcp6Row(netip.MustParseAddrPort("[::]:8443"), netip.MustParseAddrPort("[2001:db8::1]:5000"), 2, 99)

	tests := []struct {
		name string
		v6   bool
		port uint16
		buf  []byte
		want []Endpoint
		err  string
	}{
		{"全表两行", false, 0, table(2, established, listen), []Endpoint{
			{Protocol: "TCP", Local: netip.MustParseAddrPort("192.168.1.10:52123"), Remote: netip.MustParseAddrPort("93.184.216.34:443"), PID: 4321, State: 5},
			// 监听行的远端是表内填充 0.0.0.0:0——解析器如实搬运，"无远端"的
			// 话术裁断留给上层（mcp 侧 hasPeer）。
			{Protocol: "TCP", Local: netip.MustParseAddrPort("0.0.0.0:8443"), Remote: netip.MustParseAddrPort("0.0.0.0:0"), PID: 777, State: 2},
		}, ""},
		{"按端口过滤", false, 8443, table(2, established, listen), []Endpoint{
			{Protocol: "TCP", Local: netip.MustParseAddrPort("0.0.0.0:8443"), Remote: netip.MustParseAddrPort("0.0.0.0:0"), PID: 777, State: 2},
		}, ""},
		{"v6 行距", true, 8443, table(1, v6), []Endpoint{
			{Protocol: "TCP", Local: netip.MustParseAddrPort("[::]:8443"), Remote: netip.MustParseAddrPort("[2001:db8::1]:5000"), PID: 99, State: 2},
		}, ""},
		{"计数虚报视为截断", false, 0, table(2, listen), nil, "表已截断"},
		{"缺计数头", false, 0, []byte{1, 2, 3}, nil, "缺计数头"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTCP(tc.buf, tc.v6, tc.port)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("期望错误含 %q，got %v", tc.err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外错误：%v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("行数不对：%d vs %d（%+v）", len(got), len(tc.want), got)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("第 %d 行对不上\ngot  = %+v\nwant = %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestParseUDP(t *testing.T) {
	row4 := udp4Row(netip.MustParseAddr("0.0.0.0"), 5353, 2000)
	row6 := udp6Row(netip.MustParseAddr("::"), 5353, 2001)
	got, err := ParseUDP(table(1, row4), false, 5353)
	if err != nil || len(got) != 1 {
		t.Fatalf("v4 解析失败：%v %+v", err, got)
	}
	if want := (Endpoint{Protocol: "UDP", Local: netip.MustParseAddrPort("0.0.0.0:5353"), PID: 2000}); got[0] != want {
		t.Errorf("v4 行对不上\ngot  = %+v\nwant = %+v", got[0], want)
	}
	got, err = ParseUDP(table(1, row6), true, 5353)
	if err != nil || len(got) != 1 {
		t.Fatalf("v6 解析失败：%v %+v", err, got)
	}
	if want := (Endpoint{Protocol: "UDP", Local: netip.MustParseAddrPort("[::]:5353"), PID: 2001}); got[0] != want {
		t.Errorf("v6 行对不上\ngot  = %+v\nwant = %+v", got[0], want)
	}
	if got, err := ParseUDP(table(1, row4), false, 9999); err != nil || len(got) != 0 {
		t.Errorf("不匹配端口应为空：%v %+v", err, got)
	}
}

func TestTCPStateName(t *testing.T) {
	tests := []struct {
		in   uint32
		want string
	}{{0, "unknown"}, {1, "closed"}, {2, "listen"}, {5, "established"}, {11, "time-wait"}, {12, "delete-tcb"}, {99, "unknown"}}
	for _, tc := range tests {
		if got := TCPStateName(tc.in); got != tc.want {
			t.Errorf("TCPStateName(%d) = %q，want %q", tc.in, got, tc.want)
		}
	}
}
