package output

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
)

// pifmBackend transmits native FM with RDS via the pi_fm_rds helper
// (github.com/ChristopheJacquet/PiFmRds). One pi_fm_rds process is kept running
// for the lifetime of the backend so the FM carrier stays up between tracks;
// each track's audio is decoded (sox) and piped to its stdin, while RDS PS/RT
// text is pushed live through pi_fm_rds's control FIFO.
//
// NOTE: pi_fm_rds needs root/DMA access on the Pi; run radiod as root or point
// output.pifmrds.binary at a setuid/sudo wrapper. This path is verified on the
// Pi (it cannot run on a dev workstation).
type pifmBackend struct {
	binary string
	freq   string
	ps     string
	logger *slog.Logger

	decoder string // audio decode command (sox)

	startOnce sync.Once
	startErr  error
	proc      *exec.Cmd
	stdin     io.WriteCloser
	ctlPath   string
	tmpDir    string
}

func newPiFmRds(cfg *config.Config, logger *slog.Logger) *pifmBackend {
	return &pifmBackend{
		binary:  cfg.Output.PiFmRds.Binary,
		freq:    strconv.FormatFloat(cfg.Output.PiFmRds.Freq, 'f', -1, 64),
		ps:      cfg.Output.PiFmRds.PS,
		logger:  logger,
		decoder: "sox",
	}
}

// start launches pi_fm_rds once, wiring a control FIFO and an audio stdin pipe.
func (p *pifmBackend) start() error {
	p.startOnce.Do(func() {
		tmp, err := os.MkdirTemp("", "radiod-pifm-")
		if err != nil {
			p.startErr = err
			return
		}
		p.tmpDir = tmp
		p.ctlPath = filepath.Join(tmp, "rds.ctl")
		if err := exec.Command("mkfifo", p.ctlPath).Run(); err != nil {
			p.startErr = fmt.Errorf("create rds control fifo: %w", err)
			return
		}

		// #nosec G204 -- binary/freq come from validated config.
		p.proc = exec.Command(p.binary,
			"-freq", p.freq,
			"-ctl", p.ctlPath,
			"-ps", p.ps,
			"-audio", "-",
		)
		p.proc.Stderr = os.Stderr
		stdin, err := p.proc.StdinPipe()
		if err != nil {
			p.startErr = err
			return
		}
		p.stdin = stdin
		if err := p.proc.Start(); err != nil {
			p.startErr = fmt.Errorf("start %s: %w", p.binary, err)
			return
		}
		p.logger.Info("pi_fm_rds started", "freq", p.freq, "ps", p.ps)
	})
	return p.startErr
}

func (p *pifmBackend) Play(ctx context.Context, path string, meta nowplaying.Info) error {
	if err := p.start(); err != nil {
		return err
	}

	p.pushRDS(meta)

	// Decode the track and stream it into pi_fm_rds's stdin. The pipe is shared
	// across tracks so the carrier never drops.
	dec := exec.CommandContext(ctx, p.decoder, path, "-t", "wav", "-")
	dec.Stdout = p.stdin
	dec.Stderr = os.Stderr
	if err := dec.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// pushRDS writes the now-playing PS/RT to the control FIFO. Failures are logged
// but non-fatal: the audio still plays, just without updated metadata.
func (p *pifmBackend) pushRDS(meta nowplaying.Info) {
	if p.ctlPath == "" {
		return
	}
	f, err := os.OpenFile(p.ctlPath, os.O_WRONLY, 0)
	if err != nil {
		p.logger.Warn("open rds control fifo", "err", err)
		return
	}
	defer f.Close()
	if _, err := io.WriteString(f, rdsCommands(meta)); err != nil {
		p.logger.Warn("write rds control", "err", err)
	}
}

// rdsCommands renders the pi_fm_rds control commands for the metadata. PS is
// only sent when non-empty (otherwise the station name from -ps is kept).
func rdsCommands(meta nowplaying.Info) string {
	out := ""
	if meta.PS != "" {
		out += "PS " + meta.PS + "\n"
	}
	out += "RT " + meta.Text + "\n"
	return out
}

func (p *pifmBackend) Close() error {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.proc != nil && p.proc.Process != nil {
		_ = p.proc.Process.Kill()
		_ = p.proc.Wait()
	}
	if p.tmpDir != "" {
		_ = os.RemoveAll(p.tmpDir)
	}
	return nil
}
