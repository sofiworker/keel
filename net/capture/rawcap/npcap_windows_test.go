//go:build windows

package rawcap

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestPcapDevices(t *testing.T) {
	if got, _ := pcapDevice("{abc}"); got != `\Device\NPF_{abc}` {
		t.Fatal(got)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		device, index := pcapDevice(iface.Name)
		if index != iface.Index || !strings.HasPrefix(device, `\Device\NPF_`) {
			t.Fatalf("interface index=%d, got %d", iface.Index, index)
		}
	}
}

func TestNpcapClosed(t *testing.T) {
	h := &wpcapHandle{}
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ReadPacket(); !errors.Is(err, ErrHandleClosed) {
		t.Fatal(err)
	}
	if _, err := h.RawHandle(); !errors.Is(err, ErrHandleClosed) {
		t.Fatal(err)
	}
	if err := h.SetBPF(nil); !errors.Is(err, ErrHandleClosed) {
		t.Fatal(err)
	}
	if err := h.WritePacketData(nil); !errors.Is(err, ErrHandleClosed) {
		t.Fatal(err)
	}
	if h.Stats().PacketsReceived != 0 {
		t.Fatal("unexpected count")
	}
}
