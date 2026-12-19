//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package netinfo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/sofiworker/keel/net/internal/netutil"
)

// IOCounters reads interface counters from the kernel's interface RIB.
func IOCounters() ([]IOCountersStat, error) {
	stats, err := netutil.Stats(0)
	if err != nil {
		return nil, fmt.Errorf("netinfo: %w", err)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("netinfo: interfaces: %w", err)
	}
	out := make([]IOCountersStat, 0, len(stats))
	for _, iface := range ifaces {
		row, ok := stats[iface.Index]
		if !ok {
			continue
		}
		out = append(out, IOCountersStat{
			Name:      iface.Name,
			RxBytes:   row.RxBytes,
			TxBytes:   row.TxBytes,
			RxPackets: row.RxPackets,
			TxPackets: row.TxPackets,
			RxErrors:  row.RxErrors,
			TxErrors:  row.TxErrors,
			RxDropped: row.RxDropped,
			TxDropped: row.TxDropped,
		})
	}
	return out, nil
}

// The PCB and protocol-statistics sysctl layouts are private and change
// between kernel releases. Use the matching system decoder with numeric
// addresses and a stable locale, including on hosts with a custom PATH.
func netstat(ctx context.Context, args ...string) (string, error) {
	for _, path := range []string{"/usr/sbin/netstat", "/usr/bin/netstat", "/bin/netstat", "/sbin/netstat"} {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
		output, err := cmd.Output()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if ctx.Err() != nil {
			return "", fmt.Errorf("netinfo: netstat: %w", ctx.Err())
		}
		if err != nil {
			return "", fmt.Errorf("netinfo: netstat %s: %w", strings.Join(args, " "), err)
		}
		return string(output), nil
	}
	return "", fmt.Errorf("netinfo: system netstat missing: %w", ErrNotSupported)
}

// Connections returns numeric TCP and UDP endpoints, including listeners.
func Connections() ([]ConnInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := netstat(ctx, "-anW")
	if err != nil {
		output, err = netstat(ctx, "-an")
	}
	if err != nil {
		return nil, err
	}
	return parseNetstatConnections(output)
}

// ProtoCounters translates the system protocol totals to SNMP-style keys.
func ProtoCounters() (map[string]uint64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := netstat(ctx, "-ns")
	if err != nil {
		return nil, err
	}
	out := parseNetstatCounters(output)
	if len(out) == 0 {
		return nil, fmt.Errorf("netinfo: no recognized netstat counters")
	}
	return out, nil
}
