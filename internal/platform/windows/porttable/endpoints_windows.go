//go:build windows

package porttable

// 端点行解析：把 fetch 回来的原始表字节翻成结构化 Endpoint。
//
// 行距与偏移是 Win32 MIB 表的固定布局（TCP_TABLE_ENDPOINT_CLASS=5、
// UDP class=1 即 OWNER_PID 形态），与 GUI「释放端口」页在 cmd 层的实测口径
// 一致；行内端口是大端、计数与小端字段（pid/state/scope）是小端。
// 收口在平台层，上层（mcp 通道等）不许再各自摸字节。

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sort"
)

// Endpoint 一条 TCP/UDP 端点事实。UDP 行没有远端与状态语义，
// Remote 为零值、State 恒 0（MIB_UDP 的 OWNER_PID 形态不含远端）。
type Endpoint struct {
	Protocol string // "TCP" / "UDP"
	Local    netip.AddrPort
	Remote   netip.AddrPort
	PID      uint32
	State    uint32 // TCP 状态号（MIB_TCP_STATE），UDP 恒 0
}

// tcpStateNames 按 MIB_TCP_STATE 枚举号对齐（1..12；0 不是合法状态）。
var tcpStateNames = [...]string{
	"unknown", // 0：不是 MIB 状态号，如实标 unknown
	"closed", "listen", "syn-sent", "syn-received", "established",
	"fin-wait-1", "fin-wait-2", "close-wait", "closing", "last-ack", "time-wait",
	"delete-tcb",
}

// TCPStateName 把状态号折成小写词（对齐 netstat 口径），未知号如实给 unknown。
func TCPStateName(state uint32) string {
	if state >= uint32(len(tcpStateNames)) {
		return "unknown"
	}
	return tcpStateNames[state]
}

// addressAt 按行首读一个 AddrPort（v4：addr4+大端 port；v6：addr16+scope+大端 port）。
func addressAt(row []byte, v6 bool) (netip.AddrPort, bool) {
	if v6 {
		if len(row) < 24 {
			return netip.AddrPort{}, false
		}
		addr := netip.AddrFrom16([16]byte(row[:16]))
		if scope := binary.LittleEndian.Uint32(row[16:]); scope != 0 {
			addr = addr.WithZone(fmt.Sprint(scope))
		}
		return netip.AddrPortFrom(addr, binary.BigEndian.Uint16(row[20:])), true
	}
	if len(row) < 6 {
		return netip.AddrPort{}, false
	}
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte(row[:4])), binary.BigEndian.Uint16(row[4:])), true
}

// ParseTCP 解析 TCP class-5 原始表（含 4 字节计数头）；port!=0 只留本地端口
// 匹配的行，port==0 全表返回。布局：v4 行 24 字节（state4, local6+2pad,
// remote6+2pad, pid4）；v6 行 56 字节（local24, remote24, state4, pid4）。
func ParseTCP(buf []byte, v6 bool, port uint16) ([]Endpoint, error) {
	stride := 24
	if v6 {
		stride = 56
	}
	rows, err := rows(buf, stride)
	if err != nil {
		return nil, fmt.Errorf("TCP 表异常：%w", err)
	}
	var out []Endpoint
	for _, b := range rows {
		ep := Endpoint{Protocol: "TCP", PID: binary.LittleEndian.Uint32(b[stride-4:])}
		if v6 {
			ep.State = binary.LittleEndian.Uint32(b[48:])
			remote, ok := addressAt(b[24:], true)
			if !ok {
				return nil, errors.New("TCP 表行距异常（v6 远端越界）")
			}
			ep.Remote = remote
			local, ok := addressAt(b, true)
			if !ok {
				return nil, errors.New("TCP 表行距异常（v6 本地越界）")
			}
			ep.Local = local
		} else {
			ep.State = binary.LittleEndian.Uint32(b)
			remote, ok := addressAt(b[12:], false)
			if !ok {
				return nil, errors.New("TCP 表行距异常（v4 远端越界）")
			}
			ep.Remote = remote
			local, ok := addressAt(b[4:], false)
			if !ok {
				return nil, errors.New("TCP 表行距异常（v4 本地越界）")
			}
			ep.Local = local
		}
		if port == 0 || ep.Local.Port() == port {
			out = append(out, ep)
		}
	}
	return out, nil
}

// ParseUDP 解析 UDP class-1（OWNER_PID）原始表；布局：v4 行 12 字节
// （addr4+port2+pad2+pid4）、v6 行 28 字节（addr16+scope4+port2+pad2+pid4）。
// 该形态不含远端，只报本地绑定。
func ParseUDP(buf []byte, v6 bool, port uint16) ([]Endpoint, error) {
	stride := 12
	if v6 {
		stride = 28
	}
	rows, err := rows(buf, stride)
	if err != nil {
		return nil, fmt.Errorf("UDP 表异常：%w", err)
	}
	out := make([]Endpoint, 0, len(rows))
	for _, b := range rows {
		local, ok := addressAt(b, v6)
		if !ok {
			return nil, errors.New("UDP 表行距异常")
		}
		ep := Endpoint{Protocol: "UDP", Local: local, PID: binary.LittleEndian.Uint32(b[stride-4:])}
		if port == 0 || ep.Local.Port() == port {
			out = append(out, ep)
		}
	}
	return out, nil
}

// rows 校验计数头与行距，切成等距行切片。
func rows(buf []byte, stride int) ([][]byte, error) {
	if len(buf) < 4 {
		return nil, errors.New("缺计数头")
	}
	count := binary.LittleEndian.Uint32(buf)
	if uint64(count)*uint64(stride) > uint64(len(buf)-4) {
		return nil, errors.New("表已截断")
	}
	out := make([][]byte, 0, int(count))
	for i := range int(count) {
		out = append(out, buf[4+i*stride:][:stride])
	}
	return out, nil
}

// Endpoints 查一轮四表（TCP/UDP × v4/v6），返回本地端口命中 port 的端点，
// 按本地端口、协议、地址稳定排序。port==0 是全表（慎用，量随系统规模）。
func Endpoints(port uint16) ([]Endpoint, error) {
	var out []Endpoint
	for _, spec := range []struct {
		tcp, v6 bool
	}{{true, false}, {true, true}, {false, false}, {false, true}} {
		var (
			buf []byte
			err error
		)
		if spec.tcp {
			buf, err = TCP(spec.v6)
		} else {
			buf, err = UDP(spec.v6)
		}
		if err != nil {
			return nil, fmt.Errorf("读取端口表：%w", err)
		}
		var rows []Endpoint
		if spec.tcp {
			rows, err = ParseTCP(buf, spec.v6, port)
		} else {
			rows, err = ParseUDP(buf, spec.v6, port)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Local.Port() != out[j].Local.Port() {
			return out[i].Local.Port() < out[j].Local.Port()
		}
		if out[i].Protocol != out[j].Protocol {
			return out[i].Protocol < out[j].Protocol
		}
		return out[i].Local.String() < out[j].Local.String()
	})
	return out, nil
}
