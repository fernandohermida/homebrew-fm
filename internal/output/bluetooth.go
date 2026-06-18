package output

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/bluetooth"
	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
)

// sinkFinder is the slice of bluetooth.Finder the backend needs (for testing).
type sinkFinder interface {
	Current(ctx context.Context) (string, error)
}

// btBackend plays via cvlc -> bluealsa. It waits for a trusted+connected sink
// before each track (cheap once one is present).
type btBackend struct {
	finder       sinkFinder
	waitInterval time.Duration
	logger       *slog.Logger
}

func newBluetooth(cfg *config.Config, logger *slog.Logger) *btBackend {
	return &btBackend{
		finder:       bluetooth.NewFinder(),
		waitInterval: cfg.Output.Bluetooth.WaitInterval.Duration,
		logger:       logger,
	}
}

func (b *btBackend) Play(ctx context.Context, path string, _ nowplaying.Info) error {
	mac, err := b.waitForSink(ctx)
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "cvlc",
		"--intf", "dummy",
		"--no-video",
		"--play-and-exit",
		"--aout=alsa",
		"--alsa-audio-device", "bluealsa:DEV="+mac,
		path,
	)
	if err := cmd.Run(); err != nil {
		// A non-zero exit from ctx cancellation is expected on shutdown.
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("cvlc play %s: %w", path, err)
	}
	return nil
}

// waitForSink polls until a usable sink appears or ctx is cancelled.
func (b *btBackend) waitForSink(ctx context.Context) (string, error) {
	logged := false
	for {
		mac, err := b.finder.Current(ctx)
		if err == nil && mac != "" {
			return mac, nil
		}
		if !logged {
			b.logger.Info("waiting for trusted bluetooth sink")
			logged = true
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(b.waitInterval):
		}
	}
}

func (b *btBackend) Close() error { return nil }
