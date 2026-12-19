//go:build windows

package addr

import (
	"fmt"
	"math"
	"net"
	"strings"
	"unsafe"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/windows"
)

const (
	// GetAdaptersAddresses 使用 AF_UNSPEC；AF_UNSPEC for GetAdaptersAddresses.
	familyUnspec = windows.AF_UNSPEC
)

func list(iface string) ([]Address, error) {
	adapters, err := fetchAdapters()
	if err != nil {
		return nil, err
	}
	var out []Address
	for _, a := range adapters {
		if iface != "" && !strings.EqualFold(a.Name, iface) && !strings.EqualFold(a.FriendlyName, iface) {
			continue
		}
		for _, ua := range a.Unicast {
			out = append(out, Address{
				IfIndex: int(a.index(ua.IP)),
				IfName:  a.Name,
				IPNet:   ua,
				Scope:   scopeOf(ua.IP),
			})
		}
	}
	return out, nil
}

func add(a Address) error        { return changeAddress(a, "CreateUnicastIpAddressEntry") }
func deleteAddr(a Address) error { return changeAddress(a, "DeleteUnicastIpAddressEntry") }

func changeAddress(a Address, op string) error {
	adapters, err := fetchAdapters()
	if err != nil {
		return err
	}
	row, err := addressRow(a, adapters)
	if err != nil {
		return err
	}
	if err := netutil.ChangeRow(op, unsafe.Pointer(&row)); err != nil {
		return fmt.Errorf("addr: %s on interface %d: %w", a.IPNet, row.InterfaceIndex, err)
	}
	return nil
}

func addressRow(a Address, adapters []adapterInfo) (unicastRow, error) {
	var row unicastRow
	ip, prefix, err := netutil.Prefix(a.IPNet)
	if err != nil {
		return row, fmt.Errorf("addr: %w", err)
	}
	if a.Peer != nil || a.Label != "" {
		return row, fmt.Errorf("addr: peer or label: %w", ErrNotSupported)
	}
	if a.IfName == "" && a.IfIndex == 0 {
		return row, fmt.Errorf("addr: interface is required")
	}
	for _, adapter := range adapters {
		if a.IfName != "" && !strings.EqualFold(a.IfName, adapter.Name) && !strings.EqualFold(a.IfName, adapter.FriendlyName) {
			continue
		}
		index := adapter.index(ip)
		if index == 0 || a.IfIndex != 0 && int(index) != a.IfIndex {
			continue
		}
		row.InterfaceIndex = index
		addr := netutil.Sockaddr(ip, index)
		row.Address = *(*windows.RawSockaddrInet6)(unsafe.Pointer(&addr))
		row.OnLinkPrefixLength = uint8(prefix)
		row.ValidLifetime = math.MaxUint32
		row.PreferredLifetime = math.MaxUint32
		row.PrefixOrigin = windows.IpPrefixOriginManual
		row.SuffixOrigin = windows.IpSuffixOriginManual
		return row, nil
	}
	return row, fmt.Errorf("addr: interface %q (index %d) not found", a.IfName, a.IfIndex)
}

type adapterInfo struct {
	Name         string
	FriendlyName string
	IfIndex      uint32
	IPv6Index    uint32
	Unicast      []*net.IPNet
}

func (a adapterInfo) index(ip net.IP) uint32 {
	if ip.To4() == nil && a.IPv6Index != 0 {
		return a.IPv6Index
	}
	return a.IfIndex
}

// Native IPv6 scope levels. Zero retains the default for global unicast.
func scopeOf(ip net.IP) int {
	switch {
	case ip.IsLoopback():
		return 1
	case ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast():
		return 2
	case ip.To4() == nil && ip.IsMulticast():
		return int(ip.To16()[1] & 0x0f)
	case ip.To4() == nil && len(ip) == net.IPv6len && ip[0] == 0xfe && ip[1]&0xc0 == 0xc0:
		return 5
	default:
		return 0
	}
}

func fetchAdapters() ([]adapterInfo, error) {
	// 表大小可能在两次调用间变化：重试直至容纳全部条目；size=0 直接返回空。
	flags := uint32(windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER)
	for attempt := 0; attempt < 3; attempt++ {
		var size uint32
		err := windows.GetAdaptersAddresses(familyUnspec, flags, 0, nil, &size)
		if err == windows.ERROR_NO_DATA {
			return nil, nil
		}
		if err != windows.ERROR_BUFFER_OVERFLOW {
			if err != nil {
				return nil, fmt.Errorf("addr: GetAdaptersAddresses size: %w", err)
			}
		}
		if size == 0 {
			return nil, nil
		}
		buf := make([]byte, size)
		adapter := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err = windows.GetAdaptersAddresses(familyUnspec, flags, 0, adapter, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue // 表变大：重试
		}
		if err != nil {
			return nil, fmt.Errorf("addr: GetAdaptersAddresses: %w", err)
		}
		return parseAdapters(adapter), nil
	}
	return nil, fmt.Errorf("addr: adapter table keeps growing")
}

// parseAdapters 遍历 IpAdapterAddresses 链表。
// parseAdapters walks the IpAdapterAddresses linked list.
func parseAdapters(adapter *windows.IpAdapterAddresses) []adapterInfo {
	var adapters []adapterInfo
	for a := adapter; a != nil; a = a.Next {
		info := adapterInfo{
			Name:         windows.BytePtrToString(a.AdapterName),
			FriendlyName: windows.UTF16PtrToString(a.FriendlyName),
			IfIndex:      a.IfIndex,
			IPv6Index:    a.Ipv6IfIndex,
		}
		for ua := a.FirstUnicastAddress; ua != nil; ua = ua.Next {
			if ipnet := socketAddressToIPNet(ua.Address, ua.OnLinkPrefixLength); ipnet != nil {
				info.Unicast = append(info.Unicast, ipnet)
			}
		}
		adapters = append(adapters, info)
	}
	return adapters
}

func socketAddressToIPNet(sa windows.SocketAddress, prefixLen uint8) *net.IPNet {
	if sa.Sockaddr == nil {
		return nil
	}
	switch sa.Sockaddr.Addr.Family {
	case windows.AF_INET:
		sa4 := (*windows.RawSockaddrInet4)(unsafe.Pointer(sa.Sockaddr))
		ip := append(net.IP(nil), sa4.Addr[:]...)
		mask := net.CIDRMask(int(prefixLen), 32)
		if mask == nil {
			return nil
		}
		return &net.IPNet{IP: ip, Mask: mask}
	case windows.AF_INET6:
		sa6 := (*windows.RawSockaddrInet6)(unsafe.Pointer(sa.Sockaddr))
		ip := append(net.IP(nil), sa6.Addr[:]...)
		mask := net.CIDRMask(int(prefixLen), 128)
		if mask == nil {
			return nil
		}
		return &net.IPNet{IP: ip, Mask: mask}
	default:
		return nil
	}
}
