package bluetooth

import (
	"context"
	"testing"
)

func TestParseDeviceMACs(t *testing.T) {
	out := `Device AA:BB:CC:DD:EE:FF Kitchen Speaker
Device 11:22:33:44:55:66 Some Headphones
not a device line`
	macs := parseDeviceMACs(out)
	if len(macs) != 2 {
		t.Fatalf("got %d macs, want 2: %v", len(macs), macs)
	}
	if macs[0] != "AA:BB:CC:DD:EE:FF" || macs[1] != "11:22:33:44:55:66" {
		t.Errorf("unexpected macs: %v", macs)
	}
}

func TestIsTrustedConnected(t *testing.T) {
	yes := "Name: X\n\tTrusted: yes\n\tConnected: yes\n"
	if !isTrustedConnected(yes) {
		t.Error("expected trusted+connected = true")
	}
	for _, no := range []string{
		"Trusted: yes\nConnected: no\n",
		"Trusted: no\nConnected: yes\n",
		"Name: X\n",
	} {
		if isTrustedConnected(no) {
			t.Errorf("expected false for %q", no)
		}
	}
}

func TestCurrentPicksTrustedConnectedVisibleSink(t *testing.T) {
	f := &Finder{run: func(_ context.Context, name string, args ...string) (string, error) {
		switch {
		case name == "bluetoothctl" && len(args) == 1 && args[0] == "devices":
			return "Device AA:BB:CC:DD:EE:FF Speaker\nDevice 11:22:33:44:55:66 Other\n", nil
		case name == "bluealsa-aplay":
			return "**** List of PLAYBACK Bluetooth Devices ****\nAA:BB:CC:DD:EE:FF\n", nil
		case name == "bluetoothctl" && args[0] == "info" && args[1] == "AA:BB:CC:DD:EE:FF":
			return "Trusted: yes\nConnected: yes\n", nil
		case name == "bluetoothctl" && args[0] == "info":
			return "Trusted: no\nConnected: no\n", nil
		}
		return "", nil
	}}

	mac, err := f.Current(context.Background())
	if err != nil {
		t.Fatalf("Current: %v", err)
	}
	if mac != "AA:BB:CC:DD:EE:FF" {
		t.Errorf("Current = %q, want the trusted+connected+visible sink", mac)
	}
}

func TestCurrentNoSink(t *testing.T) {
	f := &Finder{run: func(_ context.Context, name string, args ...string) (string, error) {
		if name == "bluealsa-aplay" {
			return "", nil // nothing visible
		}
		return "Device AA:BB:CC:DD:EE:FF Speaker\n", nil
	}}
	mac, err := f.Current(context.Background())
	if err != nil || mac != "" {
		t.Errorf("Current = (%q, %v), want empty", mac, err)
	}
}
