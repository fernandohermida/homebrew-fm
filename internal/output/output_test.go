package output

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestNewSelectsBackend(t *testing.T) {
	bt, err := New(&config.Config{Output: config.Output{Backend: config.BackendBluetooth}}, quietLogger())
	if err != nil {
		t.Fatalf("bluetooth backend: %v", err)
	}
	if _, ok := bt.(*btBackend); !ok {
		t.Errorf("expected *btBackend, got %T", bt)
	}

	pi, err := New(&config.Config{Output: config.Output{Backend: config.BackendPiFmRds}}, quietLogger())
	if err != nil {
		t.Fatalf("pifmrds backend: %v", err)
	}
	if _, ok := pi.(*pifmBackend); !ok {
		t.Errorf("expected *pifmBackend, got %T", pi)
	}

	if _, err := New(&config.Config{Output: config.Output{Backend: "nope"}}, quietLogger()); err == nil {
		t.Error("expected error for unknown backend")
	}
}

func TestRDSCommands(t *testing.T) {
	got := rdsCommands(nowplaying.Info{PS: "KITCHEN", Text: "Now: Show"})
	want := "PS KITCHEN\nRT Now: Show\n"
	if got != want {
		t.Errorf("rdsCommands = %q, want %q", got, want)
	}
	// Empty PS is omitted so the -ps default is preserved.
	if got := rdsCommands(nowplaying.Info{Text: "Now: X"}); got != "RT Now: X\n" {
		t.Errorf("rdsCommands(no PS) = %q", got)
	}
}

// fakeFinder lets us drive the bluetooth wait loop deterministically.
type fakeFinder struct {
	macs []string // returned in order, last value repeats
	i    int
}

func (f *fakeFinder) Current(context.Context) (string, error) {
	m := f.macs[f.i]
	if f.i < len(f.macs)-1 {
		f.i++
	}
	return m, nil
}

func TestWaitForSinkCancels(t *testing.T) {
	b := &btBackend{finder: &fakeFinder{macs: []string{""}}, waitInterval: time.Hour, logger: quietLogger()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.waitForSink(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("waitForSink = %v, want context.Canceled", err)
	}
}

func TestWaitForSinkReturnsMAC(t *testing.T) {
	b := &btBackend{finder: &fakeFinder{macs: []string{"AA:BB:CC:DD:EE:FF"}}, waitInterval: time.Millisecond, logger: quietLogger()}
	mac, err := b.waitForSink(context.Background())
	if err != nil || mac != "AA:BB:CC:DD:EE:FF" {
		t.Errorf("waitForSink = (%q, %v)", mac, err)
	}
}
