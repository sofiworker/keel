//go:build !linux && !windows && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package ethtool

import (
	"fmt"
	"net"
)

func getInfo(name string) (*Info, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("ethtool: interface %s: %w", name, err)
	}
	return &Info{Speed: unknownSpeedMbps, Duplex: DuplexUnknown, LinkDetected: iface.Flags&net.FlagRunning != 0}, nil
}
