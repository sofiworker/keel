//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package gateway

import (
	"encoding/binary"
	"fmt"
	"io"
	"sync"

	"golang.org/x/sys/unix"
)

// BSD tun and macOS utun frame each packet with a network-order address family.
type framedTUN struct {
	TUN
	readMu, writeMu   sync.Mutex
	readBuf, writeBuf [maxPacketSize + 4]byte
}

func (d *framedTUN) Read(p []byte) (int, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	n, err := d.TUN.Read(d.readBuf[:])
	if err != nil {
		return 0, err
	}
	if n < 5 {
		return 0, io.ErrUnexpectedEOF
	}
	if n-4 > len(p) {
		return 0, io.ErrShortBuffer
	}
	family := binary.BigEndian.Uint32(d.readBuf[:4])
	if family != packetFamily(d.readBuf[4]) || family == 0 {
		return 0, fmt.Errorf("gateway: bad TUN address family %d", family)
	}
	return copy(p, d.readBuf[4:n]), nil
}

func (d *framedTUN) Write(p []byte) (int, error) {
	if len(p) == 0 || len(p) > maxPacketSize || packetFamily(p[0]) == 0 {
		return 0, fmt.Errorf("gateway: invalid IP packet")
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	binary.BigEndian.PutUint32(d.writeBuf[:4], packetFamily(p[0]))
	copy(d.writeBuf[4:], p)
	n, err := d.TUN.Write(d.writeBuf[:4+len(p)])
	if err == nil && n != 4+len(p) {
		err = io.ErrShortWrite
	}
	return max(0, n-4), err
}

func packetFamily(first byte) uint32 {
	switch first >> 4 {
	case 4:
		return unix.AF_INET
	case 6:
		return unix.AF_INET6
	}
	return 0
}
