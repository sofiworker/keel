//go:build windows && !386

package addr

import "golang.org/x/sys/windows"

type unicastRow = windows.MibUnicastIpAddressRow
