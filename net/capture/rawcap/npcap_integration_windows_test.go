//go:build windows && integration

package rawcap_test

import (
	"bytes"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/sofiworker/keel/net/capture/rawcap"
	"github.com/sofiworker/keel/net/packet/craft"
	"golang.org/x/net/bpf"
)

// TestNpcapLoopback captures a datagram between two sockets owned by this
// test and sends the same loopback record back to its original local port.
func TestNpcapLoopback(t *testing.T) {
	dst, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	addr := dst.LocalAddr().(*net.UDPAddr)
	src, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	const device = `\Device\NPF_Loopback`
	h, err := rawcap.OpenLive(device, rawcap.Config{Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Skipf("Npcap loopback unavailable: %v", err)
	}
	defer h.Close()
	// DLT_NULL, IPv4 without options, UDP, both endpoints on 127.0.0.1,
	// and the unique pair of local ports created above.
	ports := uint32(src.LocalAddr().(*net.UDPAddr).Port)<<16 | uint32(addr.Port)
	raw, err := bpf.Assemble([]bpf.Instruction{
		bpf.LoadAbsolute{Off: 4, Size: 1}, bpf.JumpIf{Cond: bpf.JumpEqual, Val: 0x45, SkipFalse: 9},
		bpf.LoadAbsolute{Off: 13, Size: 1}, bpf.JumpIf{Cond: bpf.JumpEqual, Val: 17, SkipFalse: 7},
		bpf.LoadAbsolute{Off: 16, Size: 4}, bpf.JumpIf{Cond: bpf.JumpEqual, Val: 0x7f000001, SkipFalse: 5},
		bpf.LoadAbsolute{Off: 20, Size: 4}, bpf.JumpIf{Cond: bpf.JumpEqual, Val: 0x7f000001, SkipFalse: 3},
		bpf.LoadAbsolute{Off: 24, Size: 4}, bpf.JumpIf{Cond: bpf.JumpEqual, Val: ports, SkipFalse: 1},
		bpf.RetConstant{Val: 128}, bpf.RetConstant{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.(interface {
		SetBPF([]bpf.RawInstruction) error
	}).SetBPF(raw); err != nil {
		t.Fatal(err)
	}
	payload := []byte("keel-npcap-loopback")
	if _, err := src.Write(payload); err != nil {
		t.Fatal(err)
	}
	receive := func() {
		t.Helper()
		_ = dst.SetReadDeadline(time.Now().Add(2 * time.Second))
		var buf [64]byte
		n, err := dst.Read(buf[:])
		if err != nil || !bytes.Equal(buf[:n], payload) {
			t.Fatalf("UDP delivery: n=%d err=%v", n, err)
		}
	}
	receive()
	pkt, err := h.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if len(pkt.Data) != 32+len(payload) || !bytes.Equal(pkt.Data[32:], payload) || h.Stats().PacketsReceived != 1 {
		t.Fatal("incorrect loopback record")
	}
	if _, err := h.ReadPacket(); !errors.Is(err, rawcap.ErrReadTimeout) {
		t.Fatalf("idle read: %v", err)
	}
	inj, err := craft.NewAFPacketInjector(device)
	if err != nil {
		t.Fatal(err)
	}
	defer inj.(io.Closer).Close()
	if err := inj.Inject(pkt.Data); err != nil {
		t.Fatal(err)
	}
	receive()
	if err := h.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.WritePacketData(pkt.Data); !errors.Is(err, rawcap.ErrHandleClosed) {
		t.Fatal(err)
	}
}
