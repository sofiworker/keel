//go:build windows && !386

package netutil

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// InterfaceRow fetches an interface without collecting traffic counters.
func InterfaceRow(index uint32) (*windows.MibIfRow2, error) {
	row := &windows.MibIfRow2{InterfaceIndex: index}
	err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, row)
	return row, err
}

// InterfaceRows returns a view valid until the caller frees the MIB table.
func InterfaceRows(table *windows.MibIfTable2) []windows.MibIfRow2 {
	return unsafe.Slice(&table.Table[0], table.NumEntries)
}
