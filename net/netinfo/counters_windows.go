//go:build windows

package netinfo

import (
	"fmt"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/windows"
)

var ipHelper = windows.NewLazySystemDLL("iphlpapi.dll")

// IOCounters reads a single consistent snapshot of the 64-bit interface MIB.
func IOCounters() ([]IOCountersStat, error) {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfTableNormal, &table); err != nil {
		return nil, fmt.Errorf("netinfo: GetIfTable2Ex: %w", err)
	}
	if table == nil {
		return nil, nil
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	out := make([]IOCountersStat, 0, table.NumEntries)
	rows := netutil.InterfaceRows(table)
	for i := range rows {
		row := &rows[i]
		name := windows.UTF16ToString(row.Alias[:])
		if name == "" {
			name = windows.UTF16ToString(row.Description[:])
		}
		out = append(out, IOCountersStat{
			Name:      name,
			RxBytes:   row.InOctets,
			TxBytes:   row.OutOctets,
			RxPackets: row.InUcastPkts + row.InNUcastPkts,
			TxPackets: row.OutUcastPkts + row.OutNUcastPkts,
			RxErrors:  row.InErrors,
			TxErrors:  row.OutErrors,
			RxDropped: row.InDiscards,
			TxDropped: row.OutDiscards,
		})
	}
	return out, nil
}

// ProtoCounters returns the IP Helper MIB counters. IPv6 uses Ip6, Tcp6,
// Udp6 and Icmp6 prefixes so the original IPv4 names stay unambiguous.
func ProtoCounters() (map[string]uint64, error) {
	out := make(map[string]uint64)
	for _, table := range []struct {
		name, proc string
		fields     []string
	}{
		{"Ip", "GetIpStatisticsEx", []string{
			"Forwarding", "DefaultTTL", "InReceives", "InHdrErrors", "InAddrErrors",
			"ForwDatagrams", "InUnknownProtos", "InDiscards", "InDelivers", "OutRequests",
			"RoutingDiscards", "OutDiscards", "OutNoRoutes", "ReasmTimeout", "ReasmReqds",
			"ReasmOKs", "ReasmFails", "FragOKs", "FragFails", "FragCreates",
			"NumIf", "NumAddr", "NumRoutes",
		}},
		{"Tcp", "GetTcpStatisticsEx", []string{
			"RtoAlgorithm", "RtoMin", "RtoMax", "MaxConn", "ActiveOpens",
			"PassiveOpens", "AttemptFails", "EstabResets", "CurrEstab", "InSegs",
			"OutSegs", "RetransSegs", "InErrs", "OutRsts", "NumConns",
		}},
		{"Udp", "GetUdpStatisticsEx", []string{"InDatagrams", "NoPorts", "InErrors", "OutDatagrams", "NumAddrs"}},
		{"Icmp", "GetIcmpStatisticsEx", nil},
	} {
		proc := ipHelper.NewProc(table.proc)
		if err := proc.Find(); err != nil {
			return nil, fmt.Errorf("netinfo: %s: %w", table.proc, err)
		}
		for _, af := range []uintptr{windows.AF_INET, windows.AF_INET6} {
			// MIB_ICMP_EX contains two sets of message/error counters and a
			// 256-entry type histogram. The other MIBs contain only DWORDs.
			var data [2 * (2 + 256)]uint32
			status, _, _ := proc.Call(uintptr(unsafe.Pointer(&data[0])), af)
			if status == uintptr(windows.ERROR_NOT_SUPPORTED) || status == uintptr(windows.ERROR_NO_DATA) {
				continue
			}
			if status != 0 {
				return nil, fmt.Errorf("netinfo: %s: %w", table.proc, windows.Errno(status))
			}
			prefix := table.name
			if af == windows.AF_INET6 {
				prefix += "6"
			}
			if table.name == "Icmp" {
				out[prefix+".InMsgs"] = uint64(data[0])
				out[prefix+".InErrors"] = uint64(data[1])
				out[prefix+".OutMsgs"] = uint64(data[258])
				out[prefix+".OutErrors"] = uint64(data[259])
			}
			for i, field := range table.fields {
				out[prefix+"."+field] = uint64(data[i])
			}
		}
	}
	if len(out) == 0 {
		return nil, ErrNotSupported
	}
	return out, nil
}
