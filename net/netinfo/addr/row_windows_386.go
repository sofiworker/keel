//go:build windows && 386

package addr

import "golang.org/x/sys/windows"

// Win32 inserts a word of padding after SOCKADDR_INET to align NET_LUID.
// The corresponding x/sys structure has 4-byte alignment on Go/386.
type unicastRow struct {
	Address                          windows.RawSockaddrInet6
	_                                uint32
	InterfaceLuid                    uint64
	InterfaceIndex                   uint32
	PrefixOrigin, SuffixOrigin       uint32
	ValidLifetime, PreferredLifetime uint32
	OnLinkPrefixLength, SkipAsSource uint8
	DadState, ScopeId                uint32
	CreationTimeStamp                windows.Filetime
}
