//go:build windows && 386

package netutil

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Win32 aligns 64-bit MIB counters on 8 bytes. Go/386 uses 4-byte alignment
// and omits the word preceding TransmitLinkSpeed. Allocate the full native
// record so GetIfEntry2Ex can write the final counter safely.
type nativeIfRow struct {
	row windows.MibIfRow2
	_   uint32
}

func (r *nativeIfRow) unpack() windows.MibIfRow2 {
	out := r.row
	offset := unsafe.Offsetof(out.TransmitLinkSpeed)
	data := unsafe.Slice((*byte)(unsafe.Pointer(r)), unsafe.Sizeof(*r))
	dst := unsafe.Slice((*byte)(unsafe.Pointer(&out)), unsafe.Sizeof(out))
	copy(dst[offset:], data[offset+4:])
	return out
}

// InterfaceRow fetches an interface without collecting traffic counters.
func InterfaceRow(index uint32) (*windows.MibIfRow2, error) {
	var raw nativeIfRow
	raw.row.InterfaceIndex = index
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &raw.row); err != nil {
		return nil, err
	}
	row := raw.unpack()
	return &row, nil
}

// InterfaceRows copies the native table, which starts after the aligned count.
func InterfaceRows(table *windows.MibIfTable2) []windows.MibIfRow2 {
	native := unsafe.Slice((*nativeIfRow)(unsafe.Add(unsafe.Pointer(table), 8)), table.NumEntries)
	rows := make([]windows.MibIfRow2, len(native))
	for i := range native {
		rows[i] = native[i].unpack()
	}
	return rows
}
