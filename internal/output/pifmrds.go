package output

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
)

// pifmBackend transmits native FM with RDS via the pi_fm_rds helper
// (github.com/ChristopheJacquet/PiFmRds). One pi_fm_rds process is kept running
// for the lifetime of the backend so the FM carrier stays up between tracks;
// each track's audio is decoded (sox) and piped to its stdin, while RDS PS/RT
// text is pushed live through pi_fm_rds's control FIFO.
//
// If pi_fm_rds dies (e.g. a DMA/GPIO hiccup), the next Play relaunches it rather
// than leaving the station silent until systemd restarts the whole daemon.
// Relaunches are throttled by minRestartInterval so a persistently broken helper
// is not spawned in a tight loop.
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

	mu        sync.Mutex
	proc      *exec.Cmd
	stdin     io.WriteCloser
	ctlPath   string
	tmpDir    string
	exited    chan struct{} // closed by the Wait goroutine when proc exits
	lastStart time.Time
	closed    bool
}

// minRestartInterval throttles pi_fm_rds relaunches so a helper that keeps dying
// isn't respawned in a hot loop.
const minRestartInterval = 5 * time.Second

func newPiFmRds(cfg *config.Config, logger *slog.Logger) *pifmBackend {
	return &pifmBackend{
		binary:  cfg.Output.PiFmRds.Binary,
		freq:    strconv.FormatFloat(cfg.Output.PiFmRds.Freq, 'f', -1, 64),
		ps:      cfg.Output.PiFmRds.PS,
		logger:  logger,
		decoder: "sox",
	}
}

// ensureRunning launches pi_fm_rds if it isn't already running, reaping any dead
// previous process first. Relaunches are throttled by minRestartInterval.
func (p *pifmBackend) ensureRunning() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.closed {
		return errors.New("pifmrds: backend closed")
	}
	if p.aliveLocked() {
		return nil
	}
	if !p.lastStart.IsZero() && time.Since(p.lastStart) < minRestartInterval {
		return fmt.Errorf("pi_fm_rds not running; waiting %s before restart", minRestartInterval)
	}
	if p.proc != nil {
		p.logger.Warn("pi_fm_rds exited; restarting")
	}
	p.teardownLocked()
	return p.launchLocked()
}

// aliveLocked reports whether the current pi_fm_rds process is still running.
func (p *pifmBackend) aliveLocked() bool {
	if p.proc == nil || p.exited == nil {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// launchLocked starts pi_fm_rds, wiring a control FIFO and an audio stdin pipe,
// and spawns a goroutine to reap it on exit. Caller must hold p.mu.
func (p *pifmBackend) launchLocked() error {
	tmp, err := os.MkdirTemp("", "radiod-pifm-")
	if err != nil {
		return err
	}
	p.tmpDir = tmp
	p.ctlPath = filepath.Join(tmp, "rds.ctl")
	if err := exec.Command("mkfifo", p.ctlPath).Run(); err != nil {
		return fmt.Errorf("create rds control fifo: %w", err)
	}

	// #nosec G204 -- binary/freq come from validated config.
	proc := exec.Command(p.binary,
		"-freq", p.freq,
		"-ctl", p.ctlPath,
		"-ps", p.ps,
		"-audio", "-",
	)
	proc.Stderr = os.Stderr
	stdin, err := proc.StdinPipe()
	if err != nil {
		return err
	}
	if err := proc.Start(); err != nil {
		return fmt.Errorf("start %s: %w", p.binary, err)
	}

	p.proc = proc
	p.stdin = stdin
	p.lastStart = time.Now()
	exited := make(chan struct{})
	p.exited = exited
	go func() {
		_ = proc.Wait()
		close(exited)
	}()
	p.logger.Info("pi_fm_rds started", "freq", p.freq, "ps", p.ps)
	return nil
}

// teardownLocked kills the current process (if any), waits for the reaper, and
// removes its temp FIFO directory. Caller must hold p.mu.
func (p *pifmBackend) teardownLocked() {
	if p.stdin != nil {
		_ = p.stdin.Close()
		p.stdin = nil
	}
	if p.proc != nil && p.proc.Process != nil {
		_ = p.proc.Process.Kill()
	}
	if p.exited != nil {
		<-p.exited // the Wait goroutine reaps the process
		p.exited = nil
	}
	p.proc = nil
	if p.tmpDir != "" {
		_ = os.RemoveAll(p.tmpDir)
		p.tmpDir = ""
	}
	p.ctlPath = ""
}

func (p *pifmBackend) Play(ctx context.Context, path string, meta nowplaying.Info) error {
	if err := p.ensureRunning(); err != nil {
		return err
	}

	p.mu.Lock()
	stdin, ctlPath := p.stdin, p.ctlPath
	p.mu.Unlock()
	if stdin == nil {
		return errors.New("pifmrds: stdin unavailable")
	}

	p.pushRDS(ctlPath, meta)

	// Decode the track and stream it into pi_fm_rds's stdin. The pipe is shared
	// across tracks so the carrier never drops. A broken pipe here usually means
	// pi_fm_rds died; the next Play's ensureRunning will relaunch it.
	dec := exec.CommandContext(ctx, p.decoder, path, "-t", "wav", "-")
	dec.Stdout = stdin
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
func (p *pifmBackend) pushRDS(ctlPath string, meta nowplaying.Info) {
	if ctlPath == "" {
		return
	}
	f, err := os.OpenFile(ctlPath, os.O_WRONLY, 0)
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
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.teardownLocked()
	return nil
}
