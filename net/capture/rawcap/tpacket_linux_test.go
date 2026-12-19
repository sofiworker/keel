//go:build linux

package rawcap

import (
	"net"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestTPacketSnapshotAndRelease(t *testing.T) {
	data := make([]byte, 4096)
	desc := (*unix.TpacketBlockDesc)(unsafe.Pointer(&data[0]))
	block := (*unix.TpacketHdrV1)(unsafe.Pointer(&desc.Hdr[0]))
	block.Block_status = unix.TP_STATUS_USER
	block.Num_pkts = 1
	block.Offset_to_first_pkt = 128
	header := (*unix.Tpacket3Hdr)(unsafe.Pointer(&data[128]))
	header.Status = unix.TP_STATUS_USER
	header.Snaplen = 7
	header.Len = 32
	header.Mac = 80
	copy(data[208:], "example")
	h := &LinuxHandle{iface: &net.Interface{Index: 7}, cfg: Config{SnapLen: 4}, ring: &tpacketRing{data: data, blockSize: len(data), blockNum: 1}}
	pkt, err := h.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if block.Block_status != unix.TP_STATUS_KERNEL || h.ring.blockHeader != nil {
		t.Fatal("block retained")
	}
	clear(data)
	if string(pkt.Data) != "exam" || pkt.Info.Length != 32 || pkt.Info.CaptureLength != 4 || pkt.Info.InterfaceIndex != 7 {
		t.Fatalf("invalid snapshot: %+v", pkt)
	}
}
