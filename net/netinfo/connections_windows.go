//go:build windows

package netinfo

import (
	"encoding/binary"
	"fmt"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Connections returns local TCP and UDP endpoints including TCP listeners.
// The UDP MIB supplies only the local address and port.
func Connections() ([]ConnInfo, error) {
	var out []ConnInfo
	for _, proto := range []string{"tcp", "udp"} {
		for _, af := range []uint32{windows.AF_INET, windows.AF_INET6} {
			rows, err := connectionTable(proto, af)
			if err != nil {
				return nil, fmt.Errorf("netinfo: %s table (family %d): %w", proto, af, err)
			}
			out = append(out, rows...)
		}
	}
	return out, nil
}

func connectionTable(proto string, af uint32) ([]ConnInfo, error) {
	name, class := "GetExtendedTcpTable", uintptr(5) // TCP_TABLE_OWNER_PID_ALL
	if proto == "udp" {
		name, class = "GetExtendedUdpTable", 1
	} // UDP_TABLE_OWNER_PID
	proc := ipHelper.NewProc(name)
	if err := proc.Find(); err != nil {
		return nil, err
	}
	var size uint32
	var buf []byte
	for range 5 {
		status, _, _ := proc.Call(uintptr(unsafe.Pointer(unsafe.SliceData(buf))), uintptr(unsafe.Pointer(&size)), 0, uintptr(af), class, 0)
		switch windows.Errno(status) {
		case windows.ERROR_INSUFFICIENT_BUFFER:
			buf = make([]byte, size)
		case windows.ERROR_NOT_SUPPORTED, windows.ERROR_NO_DATA:
			return nil, nil
		case 0:
			return parseConnectionTable(buf, proto, af == windows.AF_INET6)
		default:
			return nil, windows.Errno(status)
		}
	}
	return nil, fmt.Errorf("%s: table keeps growing", name)
}

// iprtrmib.h places the TCP state at the start of an IPv4 row and after
// both endpoints for IPv6. Ports are network-order USHORTs in DWORD fields.
func parseConnectionTable(buf []byte, proto string, v6 bool) ([]ConnInfo, error) {
	size := 12
	if v6 {
		size = 28
	}
	if proto == "tcp" {
		size *= 2
	}
	if len(buf) < 4 {
		return nil, fmt.Errorf("missing table size")
	}
	count := binary.LittleEndian.Uint32(buf)
	buf = buf[4:]
	if uint64(count) > uint64(len(buf)/size) {
		return nil, fmt.Errorf("truncated table: %d rows of %d bytes", count, size)
	}
	states := [...]string{
		"", "CLOSE", "LISTEN", "SYN_SENT", "SYN_RECV", "ESTABLISHED", "FIN_WAIT1", "FIN_WAIT2",
		"CLOSE_WAIT", "CLOSING", "LAST_ACK", "TIME_WAIT", "DELETE_TCB",
	}
	out := make([]ConnInfo, 0, count)
	for range count {
		row := buf[:size]
		buf = buf[size:]
		c := ConnInfo{Proto: proto}
		if proto == "tcp" {
			var state uint32
			if v6 {
				state = binary.LittleEndian.Uint32(row[48:])
			} else {
				state = binary.LittleEndian.Uint32(row)
				row = row[4:]
			}
			if state < uint32(len(states)) {
				c.State = states[state]
			}
		}
		width, port := 4, 4
		if v6 {
			width, port = 16, 20
		}
		c.LocalIP = append(net.IP(nil), row[:width]...)
		c.LocalPort = binary.BigEndian.Uint16(row[port:])
		if proto == "tcp" {
			remote := row[port+4:]
			c.RemoteIP = append(net.IP(nil), remote[:width]...)
			c.RemotePort = binary.BigEndian.Uint16(remote[port:])
		}
		out = append(out, c)
	}
	return out, nil
}
