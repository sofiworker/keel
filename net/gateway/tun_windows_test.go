//go:build windows

package gateway

import (
	"bytes"
	"errors"
	"io"
	"net"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exercise the Wintun ABI with pinned memory and a real Win32 wait event.
func TestWintunSession(t *testing.T) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := windows.CloseHandle(event); err != nil {
			t.Errorf("close Wintun test event: %v", err)
		}
	})
	packet := ipPacket("192.0.2.1", 8)
	sent := make([]byte, len(packet))
	var pin runtime.Pinner
	pin.Pin(&packet[0])
	pin.Pin(&sent[0])
	defer pin.Unpin()
	var releases, ends, closes, sends int
	api := wintunAPI{
		start:     windows.NewCallback(func(adapter, capacity uintptr) uintptr { return 2 }),
		readEvent: windows.NewCallback(func(session uintptr) uintptr { return uintptr(event) }),
		receive: windows.NewCallback(func(session uintptr, n *uint32) uintptr {
			*n = uint32(len(packet))
			return uintptr(unsafe.Pointer(&packet[0]))
		}),
		release:      windows.NewCallback(func(session, ptr uintptr) uintptr { releases++; return 0 }),
		allocate:     windows.NewCallback(func(session, n uintptr) uintptr { return uintptr(unsafe.Pointer(&sent[0])) }),
		send:         windows.NewCallback(func(session, ptr uintptr) uintptr { sends++; return 0 }),
		end:          windows.NewCallback(func(session uintptr) uintptr { ends++; return 0 }),
		closeAdapter: windows.NewCallback(func(adapter uintptr) uintptr { closes++; return 0 }),
	}
	d, err := api.newSession("test", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.Name() != "test" {
		t.Fatal(d.Name())
	}
	if _, err := d.Read(make([]byte, 4)); !errors.Is(err, io.ErrShortBuffer) {
		t.Fatal(err)
	}
	got := make([]byte, 100)
	n, err := d.Read(got)
	if err != nil || !bytes.Equal(got[:n], packet) {
		t.Fatalf("read %d: %v", n, err)
	}
	if n, err = d.Write(packet); err != nil || n != len(packet) || !bytes.Equal(sent, packet) {
		t.Fatalf("write %d: %v", n, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Read(got); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := d.Write(packet); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	if releases != 2 || sends != 1 || ends != 1 || closes != 1 {
		t.Fatalf("releases=%d sends=%d ends=%d closes=%d", releases, sends, ends, closes)
	}
}
