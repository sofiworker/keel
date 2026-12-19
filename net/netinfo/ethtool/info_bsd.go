//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package ethtool

import (
	"encoding/binary"
	"fmt"
	"net"
	"runtime"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/unix"
)

func getInfo(name string) (*Info, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("ethtool: interface %s: %w", name, err)
	}
	info := &Info{Speed: unknownSpeedMbps, Duplex: DuplexUnknown, LinkDetected: iface.Flags&net.FlagRunning != 0}
	if stats, err := netutil.Stats(iface.Index); err == nil {
		if speed := stats[iface.Index].Baudrate; speed > 0 {
			info.Speed = int64(speed / 1_000_000)
		}
	}
	// Loopback and some virtual interfaces have counters but no media data.
	if iface.Flags&net.FlagLoopback == 0 {
		readMedia(info, iface.Name)
	}
	return info, nil
}

func readMedia(info *Info, name string) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	// A zero count requests current status without an array of media words.
	var req [unix.SIOCGIFMEDIA >> 16 & 0x1fff]byte
	copy(req[:unix.IFNAMSIZ], name)
	// IoctlSetInt passes an untyped machine word to the libc ioctl wrapper.
	var pin runtime.Pinner
	pin.Pin(&req)
	defer pin.Unpin()
	if err := unix.IoctlSetInt(fd, unix.SIOCGIFMEDIA, int(uintptr(unsafe.Pointer(&req[0])))); err != nil {
		return
	}
	b := req[unix.IFNAMSIZ:]
	word := func(i int) uint64 {
		if runtime.GOOS == "openbsd" {
			return binary.NativeEndian.Uint64(b[i*8:])
		}
		return uint64(binary.NativeEndian.Uint32(b[i*4:]))
	}
	applyMedia(info, word(0), word(2), word(3))
}

func applyMedia(info *Info, current, status, active uint64) {
	const (
		ifmType    = 0xe0
		ifmEther   = 0x20
		ifmSubtype = 0x1f
		ifmFull    = 0x00100000
		ifmHalf    = 0x00200000
	)
	if status&1 != 0 {
		info.LinkDetected = status&2 != 0
	}
	if current&ifmType == ifmEther {
		info.AutoNegotiation = current&ifmSubtype == 0
	}
	if active&ifmType != ifmEther {
		return
	}
	switch active & (ifmFull | ifmHalf) {
	case ifmFull:
		info.Duplex = DuplexFull
	case ifmHalf:
		info.Duplex = DuplexHalf
	}
}
