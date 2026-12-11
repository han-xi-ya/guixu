package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"guixu/internal/platform/windows/porttable"
	"guixu/internal/platform/windows/procguard"
)

type releaseEndpoint struct {
	protocol      string
	local, remote netip.AddrPort
	pid, state    uint32
}
type releaseRow struct {
	releaseEndpoint
	id     procguard.Identity
	denied string
}

func releaseAddress(row []byte, v6 bool) netip.AddrPort {
	var addr netip.Addr
	pos := 4
	if v6 {
		addr = netip.AddrFrom16([16]byte(row[:16]))
		if scope := binary.LittleEndian.Uint32(row[16:]); scope != 0 {
			addr = addr.WithZone(fmt.Sprint(scope))
		}
		pos = 20
	} else {
		addr = netip.AddrFrom4([4]byte(row[:4]))
	}
	return netip.AddrPortFrom(addr, binary.BigEndian.Uint16(row[pos:]))
}

// port zero requests the listener list; a port query also includes connected TCP endpoints.
func releaseEndpoints(port uint16) ([]releaseEndpoint, error) {
	var out []releaseEndpoint
	for _, tcp := range []bool{true, false} {
		for _, v6 := range []bool{false, true} {
			stride := 12
			if tcp {
				stride = 24
			}
			if v6 {
				if tcp {
					stride = 56
				} else {
					stride = 28
				}
			}
			var buf []byte
			var err error
			if tcp {
				buf, err = porttable.TCP(v6)
			} else {
				buf, err = porttable.UDP(v6)
			}
			if err != nil {
				return nil, fmt.Errorf("读取端口表：%w", err)
			}
			if len(buf) < 4 {
				return nil, errors.New("端口表不完整")
			}
			count := binary.LittleEndian.Uint32(buf)
			if uint64(count)*uint64(stride) > uint64(len(buf)-4) {
				return nil, errors.New("端口表已截断")
			}
			for i := range int(count) {
				b := buf[4+i*stride:][:stride]
				r := releaseEndpoint{protocol: "UDP", pid: binary.LittleEndian.Uint32(b[stride-4:])}
				if tcp {
					r.protocol = "TCP"
					if v6 {
						r.state = binary.LittleEndian.Uint32(b[48:])
						r.remote = releaseAddress(b[24:], true)
					} else {
						r.state = binary.LittleEndian.Uint32(b)
						b = b[4:]
						r.remote = releaseAddress(b[8:], false)
					}
				}
				r.local = releaseAddress(b, v6)
				if port == 0 && (!tcp || r.state == 2) || port != 0 && r.local.Port() == port {
					out = append(out, r)
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].local.Port() < out[j].local.Port() })
	return out, nil
}

func releaseQuery(port uint16) ([]releaseRow, error) {
	endpoints, err := releaseEndpoints(port)
	if err != nil {
		return nil, err
	}
	type info struct {
		id  procguard.Identity
		err error
	}
	cache := map[uint32]info{}
	rows := make([]releaseRow, 0, len(endpoints))
	for _, ep := range endpoints {
		p, ok := cache[ep.pid]
		if !ok {
			h, e := procguard.OpenQuery(ep.pid)
			if e != nil {
				p.err = e
			} else {
				p.id, p.err = h.Inspect(ep.pid)
				h.Close()
			}
			cache[ep.pid] = p
		}
		row := releaseRow{releaseEndpoint: ep, id: p.id}
		if p.err != nil {
			row.denied = p.err.Error()
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// Keep the checked process handle through termination: PID reuse cannot redirect the action.
func releaseConfirmed(row releaseRow) error {
	if row.denied != "" || row.id.Path == "" || row.local.Port() == 0 {
		return errors.New("此进程不可终止")
	}
	h, err := procguard.OpenTerminate(row.pid)
	if err != nil {
		return err
	}
	defer h.Close()
	now, err := h.Inspect(row.pid)
	if err != nil {
		return err
	}
	if !strings.EqualFold(now.Path, row.id.Path) || now.Created != row.id.Created {
		return errors.New("进程身份已变化，请重新查询")
	}
	eps, err := releaseEndpoints(row.local.Port())
	if err != nil {
		return err
	}
	for _, ep := range eps {
		if ep == row.releaseEndpoint {
			return h.Terminate()
		}
	}
	return errors.New("端口归属已变化，请重新查询")
}
