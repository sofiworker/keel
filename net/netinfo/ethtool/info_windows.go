//go:build windows

package ethtool

import (
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"strings"

	"github.com/sofiworker/keel/net/internal/netutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const mediaConnectStateConnected = 1

func getInfo(name string) (*Info, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("ethtool: lookup interface: %w", err)
	}
	row, err := netutil.InterfaceRow(uint32(iface.Index))
	if err != nil {
		return nil, fmt.Errorf("ethtool: GetIfEntry2Ex: %w", err)
	}
	info := &Info{
		Driver:       windows.UTF16ToString(row.Description[:]),
		Speed:        chooseSpeedMbps(row.ReceiveLinkSpeed, row.TransmitLinkSpeed),
		Duplex:       DuplexUnknown,
		LinkDetected: row.MediaConnectState == mediaConnectStateConnected || row.MediaConnectState == 0 && row.OperStatus == windows.IfOperStatusUp,
	}
	guid := row.InterfaceGuid.String()
	readDeviceInfo(info, guid)
	readLinkState(info, guid)
	return info, nil
}

func chooseSpeedMbps(rx, tx uint64) int64 {
	if rx == math.MaxUint64 {
		rx = 0
	}
	if tx == math.MaxUint64 {
		tx = 0
	}
	if max(rx, tx) == 0 {
		return unknownSpeedMbps
	}
	return int64(max(rx, tx) / 1_000_000)
}

// Match the driver key's NetCfgInstanceId to the interface GUID. Virtual
// devices and restricted accounts can expose only the base MIB fields.
func readDeviceInfo(info *Info, guid string) {
	class := windows.GUID{
		Data1: 0x4d36e972, Data2: 0xe325, Data3: 0x11ce,
		Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18},
	}
	devices, err := windows.SetupDiGetClassDevsEx(&class, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		return
	}
	defer devices.Close()
	for i := 0; ; i++ {
		dev, err := devices.EnumDeviceInfo(i)
		if err != nil {
			return
		}
		h, err := devices.OpenDevRegKey(dev, windows.DICS_FLAG_GLOBAL, 0, windows.DIREG_DRV, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		key := registry.Key(h)
		instance, _, err := key.GetStringValue("NetCfgInstanceId")
		if err != nil || !strings.EqualFold(instance, guid) {
			_ = key.Close()
			continue
		}
		info.DriverVersion, _, _ = key.GetStringValue("DriverVersion")
		info.FirmwareVersion, _, _ = key.GetStringValue("FirmwareVersion")
		if mode, _, err := key.GetStringValue("*SpeedDuplex"); err == nil {
			applySpeedDuplex(info, mode)
		}
		_ = key.Close()
		if value, err := devices.DeviceRegistryProperty(dev, windows.SPDRP_LOCATION_INFORMATION); err == nil {
			info.BusInfo, _ = value.(string)
		}
		if info.BusInfo == "" {
			info.BusInfo, _ = devices.DeviceInstanceID(dev)
		}
		// DEVPKEY_Device_FirmwareVersion from devpkey.h.
		firmware := windows.DEVPROPKEY{
			FmtID: windows.DEVPROPGUID{
				Data1: 0x540b947e, Data2: 0x8b40, Data3: 0x45bc,
				Data4: [8]byte{0xa8, 0xa2, 0x6a, 0x0b, 0x89, 0x4c, 0xbd, 0xa2},
			},
			PID: 18,
		}
		if value, err := windows.SetupDiGetDeviceProperty(devices, dev, &firmware); err == nil {
			info.FirmwareVersion, _ = value.(string)
		}
		return
	}
}

// Standardized NDIS advanced property. Auto leaves actual duplex unknown
// until the miniport supplies OID_GEN_LINK_STATE.
func applySpeedDuplex(info *Info, mode string) {
	switch mode {
	case "0":
		info.AutoNegotiation = true
	case "1", "3", "5":
		info.Duplex = DuplexHalf
	case "2", "4", "6", "7", "8", "9", "10", "11":
		info.Duplex = DuplexFull
	}
}

func readLinkState(info *Info, guid string) {
	const ioctlNDISQueryGlobalStats = 0x170002
	const oidGenLinkState = 0x00010207
	name, err := windows.UTF16PtrFromString(`\\.\` + guid)
	if err != nil {
		return
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var oid [4]byte
	binary.LittleEndian.PutUint32(oid[:], oidGenLinkState)
	var state [40]byte
	var n uint32
	err = windows.DeviceIoControl(h, ioctlNDISQueryGlobalStats, &oid[0], uint32(len(oid)), &state[0], uint32(len(state)), &n, nil)
	if err == nil && n <= uint32(len(state)) {
		applyLinkState(info, state[:n])
	}
}

func applyLinkState(info *Info, state []byte) {
	// NDIS_LINK_STATE revision 1 has 8-byte aligned link speeds starting at 16.
	if len(state) < 40 || state[1] < 1 || binary.LittleEndian.Uint16(state[2:]) < 40 {
		return
	}
	switch binary.LittleEndian.Uint32(state[8:]) {
	case 1:
		info.Duplex = DuplexHalf
	case 2:
		info.Duplex = DuplexFull
	}
	info.AutoNegotiation = binary.LittleEndian.Uint32(state[36:])&7 != 0
}
