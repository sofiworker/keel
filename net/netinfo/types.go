package netinfo

import (
	"errors"
	"net"
)

// ErrNotSupported means the platform lacks this data source.
var ErrNotSupported = errors.New("netinfo: not supported on this platform")

// ConnInfo 描述 TCP 或 UDP 端点。UID 和 Inode 由 Linux 提供。
// ConnInfo describes a TCP or UDP endpoint. UID and Inode are Linux fields.
type ConnInfo struct {
	Proto      string // tcp / udp
	LocalIP    net.IP
	LocalPort  uint16
	RemoteIP   net.IP
	RemotePort uint16
	State      string // TCP 状态名；UDP 为空
	UID        uint32
	Inode      uint32
}

// IOCountersStat 是单网卡的收发统计。
// IOCountersStat is one interface's rx/tx counters (from /proc/net/dev).
type IOCountersStat struct {
	Name      string
	RxBytes   uint64
	RxPackets uint64
	RxErrors  uint64
	RxDropped uint64
	TxBytes   uint64
	TxPackets uint64
	TxErrors  uint64
	TxDropped uint64
}
