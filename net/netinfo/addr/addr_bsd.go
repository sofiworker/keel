//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package addr

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/unix"
)

func add(a Address) error        { return changeAddress(a, true) }
func deleteAddr(a Address) error { return changeAddress(a, false) }

func changeAddress(a Address, adding bool) error {
	iface, err := netutil.Interface(a.IfIndex, a.IfName)
	if err != nil {
		return fmt.Errorf("addr: %w", err)
	}
	ip, prefix, err := netutil.Prefix(a.IPNet)
	if err != nil {
		return fmt.Errorf("addr: %w", err)
	}
	if a.Label != "" || a.Flags != 0 {
		return fmt.Errorf("addr: flags or label: %w", ErrNotSupported)
	}
	var peer net.IP
	if a.Peer != nil {
		peer, _, err = netutil.Prefix(a.Peer)
		if err != nil || len(peer) != len(ip) {
			return fmt.Errorf("addr: invalid peer %s for %s", a.Peer, a.IPNet)
		}
	}
	if len(ip) == net.IPv6len {
		return changeIPv6(iface.Name, ip, prefix, peer, adding)
	}
	req := uint(unix.SIOCDIFADDR)
	if adding {
		req = unix.SIOCAIFADDR
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return fmt.Errorf("addr: control socket: %w", err)
	}
	defer unix.Close(fd)
	// IoctlSetString makes a byte copy (including embedded NULs) and uses
	// the platform libc ioctl where direct syscalls are unavailable.
	data := aliasRequest(iface.Name, ip, peer, a.IPNet.Mask, req)
	if err := unix.IoctlSetString(fd, req, string(data)); err != nil {
		return fmt.Errorf("addr: change %s on %s: %w", a.IPNet, iface.Name, err)
	}
	return nil
}

// The first two fields of ifaliasreq also form the prefix of ifreq used by
// SIOCDIFADDR. NetBSD's ifreq is larger than its ifaliasreq.
func aliasRequest(name string, ip, peer net.IP, mask net.IPMask, req uint) []byte {
	data := make([]byte, max(64, (req>>16)&0x1fff))
	copy(data[:unix.IFNAMSIZ], name)
	for i, field := range [][]byte{ip, peer, mask} {
		if field == nil {
			continue
		}
		p := data[unix.IFNAMSIZ+i*unix.SizeofSockaddrInet4:]
		p[0], p[1] = unix.SizeofSockaddrInet4, unix.AF_INET
		copy(p[4:8], field)
	}
	return data
}

// in6_aliasreq and in6_ifreq have different lifetime fields, sizes and ioctl
// numbers across BSD releases. Use the host utility for that ABI only.
func changeIPv6(name string, ip net.IP, prefix int, peer net.IP, adding bool) error {
	args := []string{name, "inet6", ip.String(), "-alias"}
	if adding {
		args = []string{name, "inet6", fmt.Sprintf("%s/%d", ip, prefix)}
		if peer != nil {
			args = append(args, peer.String())
		}
		args = append(args, "alias")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "/sbin/ifconfig", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("addr: IPv6 alias on %s: %w: %s", name, err, strings.TrimSpace(string(output)))
	}
	return nil
}
