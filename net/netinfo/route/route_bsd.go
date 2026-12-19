//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package route

import (
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"time"

	"github.com/sofiworker/keel/net/internal/netutil"
	rib "golang.org/x/net/route"
	"golang.org/x/sys/unix"
)

func listRoutes(family int) ([]Route, error) {
	af := unix.AF_UNSPEC
	switch family {
	case 0:
	case 4:
		af = unix.AF_INET
	case 6:
		af = unix.AF_INET6
	default:
		return nil, fmt.Errorf("route: invalid family %d", family)
	}
	buf, err := rib.FetchRIB(af, rib.RIBTypeRoute, 0)
	if err != nil {
		return nil, fmt.Errorf("route: read routing table: %w", err)
	}
	messages, err := rib.ParseRIB(rib.RIBTypeRoute, buf)
	if err != nil {
		return nil, fmt.Errorf("route: parse routing table: %w", err)
	}
	names := interfaceNames()
	var out []Route
	for _, msg := range messages {
		m, ok := msg.(*rib.RouteMessage)
		if !ok || m.Err != nil {
			continue
		}
		r, ok := fromMessage(m)
		if !ok {
			continue
		}
		r.IfName = names[r.IfIndex]
		out = append(out, r)
	}
	return out, nil
}

func fromMessage(m *rib.RouteMessage) (Route, bool) {
	var r Route
	ip := messageIP(m, unix.RTAX_DST)
	if ip == nil {
		return r, false
	}
	mask := net.IPMask(messageIP(m, unix.RTAX_NETMASK))
	if m.Flags&unix.RTF_HOST != 0 {
		mask = net.CIDRMask(len(ip)*8, len(ip)*8)
	} else if mask == nil && ip.IsUnspecified() {
		mask = net.CIDRMask(0, len(ip)*8)
	}
	if _, bits := mask.Size(); bits != len(ip)*8 {
		return r, false
	}
	r.Dst = &net.IPNet{IP: ip.Mask(mask), Mask: mask}
	r.IfIndex = m.Index
	r.Gw = messageIP(m, unix.RTAX_GATEWAY)
	if r.Gw.IsUnspecified() {
		r.Gw = nil
	}
	r.Src = messageIP(m, unix.RTAX_IFA)
	return r, true
}

func messageIP(m *rib.RouteMessage, slot int) net.IP {
	if slot >= len(m.Addrs) {
		return nil
	}
	switch a := m.Addrs[slot].(type) {
	case *rib.Inet4Addr:
		return a.IP[:]
	case *rib.Inet6Addr:
		return a.IP[:]
	}
	return nil
}

func ribAddress(ip net.IP, index int) rib.Addr {
	if len(ip) == net.IPv4len {
		return &rib.Inet4Addr{IP: [4]byte(ip)}
	}
	v6 := &rib.Inet6Addr{IP: [16]byte(ip)}
	if ip.IsLinkLocalUnicast() {
		v6.ZoneID = index
	}
	return v6
}

func routeMessage(r Route, operation int) (*rib.RouteMessage, error) {
	dst, prefix, gw, err := routeTarget(r)
	if err != nil {
		return nil, err
	}
	if r.Table != 0 || r.Type != 0 || r.Priority != 0 || r.Protocol != 0 || r.Scope != 0 {
		return nil, fmt.Errorf("route: platform-specific route attributes: %w", ErrNotSupported)
	}
	m := &rib.RouteMessage{
		Type:  operation,
		Flags: unix.RTF_UP | unix.RTF_STATIC,
		ID:    uintptr(os.Getpid()),
		Seq:   int(routeSeq.Add(1)),
		Addrs: make([]rib.Addr, unix.RTAX_MAX),
	}
	if r.IfIndex != 0 || r.IfName != "" || gw.IsUnspecified() || gw.IsLinkLocalUnicast() {
		iface, err := netutil.Interface(r.IfIndex, r.IfName)
		if err != nil {
			return nil, fmt.Errorf("route: %w", err)
		}
		m.Index = iface.Index
		m.Addrs[unix.RTAX_IFP] = &rib.LinkAddr{Index: iface.Index, Name: iface.Name}
	}
	m.Addrs[unix.RTAX_DST] = ribAddress(dst, m.Index)
	if prefix == len(dst)*8 {
		m.Flags |= unix.RTF_HOST
	} else {
		m.Addrs[unix.RTAX_NETMASK] = ribAddress(net.IP(net.CIDRMask(prefix, len(dst)*8)), 0)
	}
	if gw.IsUnspecified() {
		m.Addrs[unix.RTAX_GATEWAY] = m.Addrs[unix.RTAX_IFP]
	} else {
		m.Flags |= unix.RTF_GATEWAY
		m.Addrs[unix.RTAX_GATEWAY] = ribAddress(gw, m.Index)
	}
	if r.Src != nil {
		src := r.Src.To4()
		if src == nil {
			src = r.Src.To16()
		}
		if len(src) != len(dst) {
			return nil, fmt.Errorf("route: invalid source %v", r.Src)
		}
		m.Addrs[unix.RTAX_IFA] = ribAddress(src, m.Index)
	}
	return m, nil
}

// Concurrent routing sockets can see each other's acknowledgements.
var routeSeq atomic.Uint32

func addRoute(r Route) error    { return changeRoute(r, unix.RTM_ADD) }
func deleteRoute(r Route) error { return changeRoute(r, unix.RTM_DELETE) }

func changeRoute(r Route, operation int) error {
	m, err := routeMessage(r, operation)
	if err != nil {
		return err
	}
	data, err := m.Marshal()
	if err != nil {
		return fmt.Errorf("route: marshal request: %w", err)
	}
	fd, err := unix.Socket(unix.AF_ROUTE, unix.SOCK_RAW, 0)
	if err != nil {
		return fmt.Errorf("route: open routing socket: %w", err)
	}
	defer unix.Close(fd)
	unix.CloseOnExec(fd)
	if err := unix.SetNonblock(fd, true); err != nil {
		return fmt.Errorf("route: set nonblocking: %w", err)
	}
	n, err := unix.Write(fd, data)
	if err != nil {
		return fmt.Errorf("route: change %v via %v: %w", r.Dst, r.Gw, err)
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return awaitAck(fd, m)
}

func awaitAck(fd int, m *rib.RouteMessage) error {
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	buf := make([]byte, 65536)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		n, err := unix.Poll(fds, max(1, int(time.Until(deadline).Milliseconds())))
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return fmt.Errorf("route: wait for acknowledgement: %w", err)
		}
		if n == 0 {
			break
		}
		n, err = unix.Read(fd, buf)
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		if err != nil {
			return fmt.Errorf("route: read acknowledgement: %w", err)
		}
		msgs, err := rib.ParseRIB(rib.RIBTypeRoute, buf[:n])
		if err != nil {
			return fmt.Errorf("route: decode acknowledgement: %w", err)
		}
		for _, msg := range msgs {
			reply, ok := msg.(*rib.RouteMessage)
			if !ok || reply.ID != m.ID || reply.Seq != m.Seq || reply.Type != m.Type {
				continue
			}
			if reply.Err != nil {
				return fmt.Errorf("route: kernel rejected change: %w", reply.Err)
			}
			return nil
		}
	}
	return fmt.Errorf("route: acknowledgement: %w", os.ErrDeadlineExceeded)
}
