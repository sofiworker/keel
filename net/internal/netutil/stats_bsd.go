//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package netutil

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

// InterfaceStats is the common 64-bit part of the BSD if_data structure.
type InterfaceStats struct {
	Baudrate                                 uint64
	RxPackets, RxErrors, TxPackets, TxErrors uint64
	RxBytes, TxBytes, RxDropped, TxDropped   uint64
}

// Stats reads one interface or the entire table when index is zero.
func Stats(index int) (map[int]InterfaceStats, error) {
	data, err := route.FetchRIB(unix.AF_UNSPEC, interfaceRIB, index)
	if err != nil {
		return nil, fmt.Errorf("interface routing table: %w", err)
	}
	return parseStats(data)
}

func parseStats(data []byte) (map[int]InterfaceStats, error) {
	result := make(map[int]InterfaceStats)
	for len(data) > 0 {
		if len(data) < 4 {
			return nil, fmt.Errorf("short interface message header")
		}
		n := int(binary.NativeEndian.Uint16(data))
		if n < 4 || n > len(data) {
			return nil, fmt.Errorf("invalid interface message length %d", n)
		}
		msg := data[:n]
		data = data[n:]
		if msg[3] != interfaceMessage {
			continue
		}
		if len(msg) < baudOffset+11*8 {
			return nil, fmt.Errorf("truncated interface counters")
		}
		index := int(binary.NativeEndian.Uint16(msg[unsafe.Offsetof(unix.IfMsghdr{}.Index):]))
		// if_data starts with device-dependent fields. The 64-bit counters
		// from baudrate through iqdrops are contiguous on these kernels.
		field := func(i int) uint64 { return binary.NativeEndian.Uint64(msg[baudOffset+i*8:]) }
		stats := InterfaceStats{
			Baudrate:  field(0),
			RxPackets: field(1),
			RxErrors:  field(2),
			TxPackets: field(3),
			TxErrors:  field(4),
			RxBytes:   field(6),
			TxBytes:   field(7),
			RxDropped: field(10),
		}
		if txDropOffset != 0 && len(msg) >= txDropOffset+8 {
			stats.TxDropped = binary.NativeEndian.Uint64(msg[txDropOffset:])
		}
		result[index] = stats
	}
	return result, nil
}
