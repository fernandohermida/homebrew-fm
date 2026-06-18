// Package output abstracts the transmit path behind a Backend interface so the
// supervisor stays transmit-agnostic. Two backends are provided: bluetooth
// (cvlc -> bluealsa, the original behaviour) and pifmrds (native FM + RDS).
package output

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
)

// Backend plays a single media file to completion, blocking until the track
// ends or ctx is cancelled. meta carries now-playing info for backends that can
// surface it (RDS); others ignore it.
type Backend interface {
	Play(ctx context.Context, path string, meta nowplaying.Info) error
	Close() error
}

// New constructs the backend selected in cfg.
func New(cfg *config.Config, logger *slog.Logger) (Backend, error) {
	if logger == nil {
		logger = slog.Default()
	}
	switch cfg.Output.Backend {
	case config.BackendBluetooth:
		return newBluetooth(cfg, logger), nil
	case config.BackendPiFmRds:
		return newPiFmRds(cfg, logger), nil
	default:
		return nil, fmt.Errorf("unknown output backend %q", cfg.Output.Backend)
	}
}
