//go:build integration && (linux || darwin)

package gateway

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// A fresh, unconfigured device is destroyed when the sole descriptor closes.
func TestTUNNativeClose(t *testing.T) {
	d, err := OpenTUN(context.Background(), "")
	if errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) {
		t.Skipf("TUN unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if d.Name() == "" {
		_ = d.Close()
		t.Fatal("missing assigned device name")
	}
	done := make(chan error, 1)
	go func() { _, err := d.Read(make([]byte, maxPacketSize)); done <- err }()
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not interrupt Read")
	}
}
