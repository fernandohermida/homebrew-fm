// Package bluetooth discovers a usable Bluetooth audio sink, replacing
// current_bt_speaker.sh. A sink is usable only if it is Trusted AND Connected
// (per bluetoothctl) AND visible to bluealsa-aplay.
package bluetooth

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
)

// Finder probes the system for a usable sink.
type Finder struct {
	// run executes a command and returns combined stdout; overridable in tests.
	run func(ctx context.Context, name string, args ...string) (string, error)
}

// NewFinder returns a Finder backed by the real bluetoothctl/bluealsa tools.
func NewFinder() *Finder {
	return &Finder{run: runCmd}
}

func runCmd(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

// Current returns the MAC of the first usable sink, or "" if none is ready.
func (f *Finder) Current(ctx context.Context) (string, error) {
	devices, err := f.run(ctx, "bluetoothctl", "devices")
	if err != nil {
		return "", err
	}
	aplay, err := f.run(ctx, "bluealsa-aplay", "-l")
	if err != nil {
		// bluealsa not ready yet; treat as no sink rather than a hard error.
		return "", nil
	}

	for _, mac := range parseDeviceMACs(devices) {
		info, err := f.run(ctx, "bluetoothctl", "info", mac)
		if err != nil {
			continue
		}
		if isTrustedConnected(info) && strings.Contains(aplay, mac) {
			return mac, nil
		}
	}
	return "", nil
}

var macLine = regexp.MustCompile(`(?m)^Device\s+([0-9A-Fa-f:]{17})\b`)

// parseDeviceMACs extracts MAC addresses from `bluetoothctl devices` output.
func parseDeviceMACs(out string) []string {
	var macs []string
	for _, m := range macLine.FindAllStringSubmatch(out, -1) {
		macs = append(macs, m[1])
	}
	return macs
}

// isTrustedConnected reports whether `bluetoothctl info <mac>` output shows the
// device as both trusted and connected.
func isTrustedConnected(info string) bool {
	return strings.Contains(info, "Trusted: yes") && strings.Contains(info, "Connected: yes")
}
