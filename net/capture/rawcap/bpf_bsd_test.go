//go:build darwin || freebsd || netbsd || openbsd || dragonfly || solaris

package rawcap

import (
	"errors"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestBPFRecordBatch(t *testing.T) {
	record := func(s string) []byte {
		hdr := unix.BpfHdr{Caplen: uint32(len(s)), Datalen: 64, Hdrlen: uint16(bpfMinHeader)}
		hdr.Tstamp.Sec = 17
		hdr.Tstamp.Usec = 42
		n := (len(s) + bpfMinHeader + unix.BPF_ALIGNMENT - 1) &^ (unix.BPF_ALIGNMENT - 1)
		b := make([]byte, n)
		copy(b, unsafe.Slice((*byte)(unsafe.Pointer(&hdr)), bpfMinHeader))
		copy(b[bpfMinHeader:], s)
		return b
	}
	b := append(record("first"), record("last")...)
	h := &bpfHandle{pending: b, snapLen: 4}
	for _, want := range []string{"firs", "last"} {
		p, err := h.ReadPacket()
		if err != nil || string(p.Data) != want || p.Info.Length != 64 || p.Info.Timestamp.UnixMicro() != 17000042 {
			t.Fatalf("%v %v", p, err)
		}
	}
	if h.Stats().PacketsReceived != 2 || len(h.pending) != 0 {
		t.Fatal("batch incomplete")
	}
	for _, short := range [][]byte{b[:1], b[:bpfMinHeader], make([]byte, bpfMinHeader)} {
		if _, _, err := parseBPFPacket(short, 4); err == nil {
			t.Fatal("accepted malformed record")
		}
	}
	h.fd = -1
	if _, err := h.ReadPacket(); !errors.Is(err, ErrHandleClosed) {
		t.Fatal(err)
	}
	if err := h.WritePacketData(b); !errors.Is(err, ErrHandleClosed) {
		t.Fatal(err)
	}
}
