//go:build windows

package ethtool

import (
	"encoding/binary"
	"testing"
)

func TestLinkState(t *testing.T) {
	info := Info{Duplex: DuplexUnknown}
	applySpeedDuplex(&info, "0")
	if !info.AutoNegotiation || info.Duplex != DuplexUnknown {
		t.Fatal(info)
	}
	state := make([]byte, 40)
	state[1] = 1
	binary.LittleEndian.PutUint16(state[2:], 40)
	binary.LittleEndian.PutUint32(state[8:], 2)
	applyLinkState(&info, state[:39])
	if info.Duplex != DuplexUnknown {
		t.Fatal("accepted truncated state")
	}
	applyLinkState(&info, state)
	if info.Duplex != DuplexFull || info.AutoNegotiation {
		t.Fatal(info)
	}
	binary.LittleEndian.PutUint32(state[8:], 1)
	binary.LittleEndian.PutUint32(state[36:], 4)
	applyLinkState(&info, state)
	if info.Duplex != DuplexHalf || !info.AutoNegotiation {
		t.Fatal(info)
	}
}

func TestChooseSpeedMbps(t *testing.T) {
	cases := []struct {
		name     string
		rx       uint64
		tx       uint64
		expected int64
	}{
		{name: "rx preferred", rx: 2_000_000, tx: 1_000_000, expected: 2},
		{name: "tx preferred", rx: 1_000_000, tx: 3_000_000, expected: 3},
		{name: "zero", rx: 0, tx: 0, expected: unknownSpeedMbps},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			if got := chooseSpeedMbps(tc.rx, tc.tx); got != tc.expected {
				t.Fatalf("chooseSpeedMbps() = %d, want %d", got, tc.expected)
			}
		})
	}
}
