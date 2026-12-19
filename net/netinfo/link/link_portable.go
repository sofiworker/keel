//go:build !linux && !windows

package link

import (
	"fmt"
	"net"

	"github.com/sofiworker/keel/net/netinfo/ethtool"
)

func listLinks() ([]Link, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("link: interfaces: %w", err)
	}
	result := make([]Link, 0, len(ifaces))
	for _, iface := range ifaces {
		up := iface.Flags&net.FlagUp != 0
		state := "down"
		if up {
			state = "up"
		}
		result = append(result, Link{
			Index:        iface.Index,
			Name:         iface.Name,
			MTU:          iface.MTU,
			HardwareAddr: iface.HardwareAddr,
			Flags:        iface.Flags,
			OperState:    state,
			Up:           up,
			SpeedMbps:    UnknownSpeedMbps,
			Duplex:       ethtool.DuplexUnknown,
			LinkDetected: iface.Flags&net.FlagRunning != 0,
		})
	}
	return result, nil
}
