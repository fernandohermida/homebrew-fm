// Package supervisor runs the radio as a long-lived PLAY <-> MAINTAIN state
// machine. PLAY builds and transmits a playlist; MAINTAIN downloads new episodes
// (with maintenance music covering the work) and applies retention to the played
// playlist. The cycle repeats until the context is cancelled.
package supervisor

import (
	"context"
	"math/rand"
	"time"

	"log/slog"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/feeds"
	"github.com/fernandohermida/homebrew-fm/internal/fetch"
	"github.com/fernandohermida/homebrew-fm/internal/library"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
	"github.com/fernandohermida/homebrew-fm/internal/output"
	"github.com/fernandohermida/homebrew-fm/internal/playlist"
	"github.com/fernandohermida/homebrew-fm/internal/retention"
)

// Supervisor wires the phases together.
type Supervisor struct {
	Cfg        *config.Config
	Lib        *library.Library
	Backend    output.Backend
	Parser     *feeds.Parser
	Downloader *fetch.Downloader
	Builder    *playlist.Builder
	Retainer   *retention.Retainer
	Logger     *slog.Logger
	Rand       *rand.Rand
	// Status, if non-nil, is updated as phases and tracks change so the web UI
	// can show what's playing. It is optional; nil disables status tracking.
	Status *Status
}

// Run loops PLAY -> MAINTAIN until ctx is cancelled, then returns ctx.Err().
func (s *Supervisor) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		played := s.play(ctx)
		if ctx.Err() != nil {
			break
		}
		s.maintain(ctx, played)
	}
	return ctx.Err()
}

// RunOnce performs a single PLAY then MAINTAIN cycle (useful for testing on the
// Pi without committing to the infinite loop).
func (s *Supervisor) RunOnce(ctx context.Context) {
	played := s.play(ctx)
	if ctx.Err() == nil {
		s.maintain(ctx, played)
	}
}

// play builds a playlist and transmits each track, returning the paths that
// actually played (for retention).
func (s *Supervisor) play(ctx context.Context) []string {
	s.Status.setPhase(PhasePlay)
	paths, err := s.Builder.Build()
	if err != nil {
		s.Logger.Error("playlist build failed", "err", err)
		s.Status.setError("playlist build failed: " + err.Error())
		return nil
	}
	s.Logger.Info("play phase: built playlist", "tracks", len(paths))
	s.Status.setPlaylistLen(len(paths))

	played := make([]string, 0, len(paths))
	for _, p := range paths {
		if ctx.Err() != nil {
			break
		}
		meta := nowplaying.For(p, s.Lib, s.Cfg.Output.PiFmRds.PS)
		s.Logger.Info("now playing", "label", meta.Label)
		s.Status.setNowPlaying(meta.Label, meta.Text)
		if err := s.Backend.Play(ctx, p, meta); err != nil {
			if ctx.Err() != nil {
				break
			}
			s.Logger.Warn("playback error", "file", p, "err", err)
			continue
		}
		played = append(played, p)
	}
	return played
}

// maintain downloads new content (covered by maintenance music) then applies
// retention to the just-played playlist.
func (s *Supervisor) maintain(ctx context.Context, played []string) {
	s.Status.setPhase(PhaseMaintain)
	s.Logger.Info("maintenance phase: starting downloads")
	s.playMusicWhileRunning(ctx, s.downloadAll)

	if ctx.Err() != nil {
		return
	}
	s.Logger.Info("maintenance phase: applying retention", "played", len(played))
	if err := s.Retainer.Apply(played); err != nil {
		s.Logger.Warn("retention error", "err", err)
	}
}

// downloadAll fetches every feed and syncs new episodes to disk.
func (s *Supervisor) downloadAll(ctx context.Context) {
	for _, f := range s.Cfg.Feeds {
		if ctx.Err() != nil {
			return
		}
		dir, err := s.Lib.FeedDir(f.Category, f.Name)
		if err != nil {
			s.Logger.Warn("feed dir error", "feed", f.Name, "err", err)
			continue
		}
		eps, err := s.Parser.Fetch(ctx, f.URL)
		if err != nil {
			s.Logger.Warn("feed fetch failed", "feed", f.Name, "err", err)
			continue
		}
		results, err := s.Downloader.Sync(ctx, dir, eps)
		if err != nil {
			s.Logger.Warn("feed sync failed", "feed", f.Name, "err", err)
			continue
		}
		s.Logger.Info("feed synced", "feed", f.Name, "downloaded", countDownloaded(results))
	}
}

func countDownloaded(results []fetch.Result) int {
	n := 0
	for _, r := range results {
		if r.Err == nil && !r.Skipped {
			n++
		}
	}
	return n
}

// playMusicWhileRunning runs work in the background, filling the time with
// random maintenance-music tracks (one at a time, never interrupting a track).
// It returns once work has finished.
func (s *Supervisor) playMusicWhileRunning(ctx context.Context, work func(context.Context)) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		work(ctx)
	}()

	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			<-done // let work observe cancellation and unwind
			return
		default:
		}

		track := s.randomMaintenanceTrack()
		if track == "" {
			// No maintenance music: idle until work finishes or ctx ends.
			select {
			case <-done:
				return
			case <-ctx.Done():
				<-done
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		meta := nowplaying.For(track, s.Lib, s.Cfg.Output.PiFmRds.PS)
		_ = s.Backend.Play(ctx, track, meta)
	}
}

func (s *Supervisor) randomMaintenanceTrack() string {
	tracks := playlist.ListAudio(s.Lib, library.DirMaintenanceMusic)
	if len(tracks) == 0 {
		return ""
	}
	return tracks[s.Rand.Intn(len(tracks))]
}
