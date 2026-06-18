// Package playlist builds the ordered loop playlist from the configured block
// rotation. Each block token expands to one media file, SHOW blocks prefer
// unused fresh episodes (falling back oldest-first to the backup pools), and a
// no-repeat window spaces out replays.
package playlist

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"io/fs"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/library"
)

// Logger is the minimal logging surface the builder needs.
type Logger interface {
	Warn(msg string, args ...any)
}

// Scheduler selects the active block rotation for a given time (dayparting).
type Scheduler interface {
	ActiveBlocks(t time.Time) []config.Block
}

// Builder assembles playlists for a runtime library.
type Builder struct {
	Lib    *library.Library
	Cfg    *config.Config
	Rand   *rand.Rand
	Logger Logger
	// Schedule, when set, chooses the active rotation by time of day; otherwise
	// the default Cfg.Playlist.Blocks rotation is always used.
	Schedule Scheduler
	// Now supplies the current time (overridable in tests).
	Now func() time.Time
}

// New returns a Builder seeded with a time-based RNG.
func New(lib *library.Library, cfg *config.Config, logger Logger) *Builder {
	return &Builder{
		Lib:    lib,
		Cfg:    cfg,
		Rand:   rand.New(rand.NewSource(time.Now().UnixNano())),
		Logger: logger,
		Now:    time.Now,
	}
}

// Build selects one media file per block, writes the loop playlist to disk, and
// returns the ordered file paths.
func (b *Builder) Build() ([]string, error) {
	blocks := b.activeBlocks()
	out := make([]string, 0, len(blocks))
	recent := newRecentTracker(b.Cfg.Playlist.NoRepeatWithin)
	usedShows := map[string]bool{}

	for _, block := range blocks {
		path := b.pick(block, recent, usedShows)
		if path == "" {
			if b.Logger != nil {
				b.Logger.Warn("no media available for block", "block", string(block))
			}
			continue
		}
		out = append(out, path)
		recent.add(path)
	}

	if err := b.write(out); err != nil {
		return nil, err
	}
	return out, nil
}

// activeBlocks returns the block rotation in effect, consulting the dayparting
// schedule when one is configured.
func (b *Builder) activeBlocks() []config.Block {
	if b.Schedule != nil {
		now := time.Now
		if b.Now != nil {
			now = b.Now
		}
		return b.Schedule.ActiveBlocks(now())
	}
	return b.Cfg.Playlist.Blocks
}

func (b *Builder) pick(block config.Block, recent *recentTracker, usedShows map[string]bool) string {
	switch block {
	case config.BlockNews:
		return b.choose(b.listAudio(library.DirNews), recent)
	case config.BlockJingle:
		return b.choose(b.listAudio(library.DirJingles), recent)
	case config.BlockMusic:
		return b.choose(b.listAudio(library.DirMusic), recent)
	case config.BlockEgg:
		return b.choose(b.listAudio(library.DirEggs), recent)
	case config.BlockShow:
		return b.pickShow(recent, usedShows)
	case config.BlockRandom:
		return b.pick(b.weightedBlock(), recent, usedShows)
	default:
		if b.Logger != nil {
			b.Logger.Warn("unknown block", "block", string(block))
		}
		return ""
	}
}

// weightedBlock chooses a content block by weight for a RANDOM slot. The pool is
// the blocks listed in [playlist.weights] with weight > 0; if no weights are
// configured, all content blocks are equally likely.
func (b *Builder) weightedBlock() config.Block {
	weights := b.Cfg.Playlist.Weights
	type wb struct {
		block  config.Block
		weight int
	}
	var pool []wb
	total := 0
	if len(weights) == 0 {
		for _, blk := range config.ContentBlocks {
			pool = append(pool, wb{blk, 1})
			total++
		}
	} else {
		for _, blk := range config.ContentBlocks {
			if w := weights[blk]; w > 0 {
				pool = append(pool, wb{blk, w})
				total += w
			}
		}
	}
	if total == 0 {
		return config.BlockMusic
	}
	n := b.Rand.Intn(total)
	for _, p := range pool {
		if n < p.weight {
			return p.block
		}
		n -= p.weight
	}
	return pool[len(pool)-1].block
}

// pickShow prefers a fresh, not-yet-used episode from dailyshow/weeklyshow;
// otherwise it falls back to the oldest backup episode not yet used in this
// build.
func (b *Builder) pickShow(recent *recentTracker, usedShows map[string]bool) string {
	fresh := excluding(b.listAudio(library.DirDailyShow, library.DirWeeklyShow), usedShows)
	if pick := b.choose(fresh, recent); pick != "" {
		usedShows[pick] = true
		return pick
	}

	// Fallback: oldest-first across the backup pools.
	backups := b.listAudioByAge(library.DirBackupDaily, library.DirBackupWeekly)
	var firstUnused string
	for _, f := range backups {
		if usedShows[f.path] {
			continue
		}
		if firstUnused == "" {
			firstUnused = f.path
		}
		if !recent.has(f.path) {
			usedShows[f.path] = true
			return f.path
		}
	}
	if firstUnused != "" {
		usedShows[firstUnused] = true
	}
	return firstUnused
}

// choose returns a uniformly random candidate, preferring those outside the
// no-repeat window; if every candidate is within the window it picks any.
func (b *Builder) choose(cands []string, recent *recentTracker) string {
	if len(cands) == 0 {
		return ""
	}
	fresh := cands[:0:0]
	for _, c := range cands {
		if !recent.has(c) {
			fresh = append(fresh, c)
		}
	}
	pool := fresh
	if len(pool) == 0 {
		pool = cands
	}
	return pool[b.Rand.Intn(len(pool))]
}

func (b *Builder) write(paths []string) error {
	out := b.Lib.PlaylistPath()
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	content := strings.Join(paths, "\n")
	if content != "" {
		content += "\n"
	}
	if err := os.WriteFile(out, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write playlist %s: %w", out, err)
	}
	return nil
}

// listAudio walks the given top-level directories (relative to base) and
// returns all audio file paths.
func (b *Builder) listAudio(dirs ...string) []string {
	return ListAudio(b.Lib, dirs...)
}

// ListAudio walks the given top-level directories of lib and returns all audio
// file paths. Each dir expands to every scan root via lib.Roots (base plus the
// external media root for music/jingles/eggs), and each root is walked
// recursively, so nested album folders are flattened into the pool. Exported for
// reuse (e.g. maintenance-music selection).
func ListAudio(lib *library.Library, dirs ...string) []string {
	var out []string
	for _, d := range dirs {
		for _, root := range lib.Roots(d) {
			_ = filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
				if err != nil {
					return nil // skip unreadable entries/missing dirs
				}
				if !de.IsDir() && library.IsAudio(p) {
					out = append(out, p)
				}
				return nil
			})
		}
	}
	return out
}

type agedFile struct {
	path string
	mod  time.Time
}

// listAudioByAge returns audio files across dirs sorted oldest modification
// time first (so the least-recently-touched backup is reused first).
func (b *Builder) listAudioByAge(dirs ...string) []agedFile {
	var out []agedFile
	for _, d := range dirs {
		root := b.Lib.Path(d)
		_ = filepath.WalkDir(root, func(p string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() || !library.IsAudio(p) {
				return nil
			}
			info, err := de.Info()
			if err != nil {
				return nil
			}
			out = append(out, agedFile{path: p, mod: info.ModTime()})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.Before(out[j].mod) })
	return out
}

func excluding(paths []string, exclude map[string]bool) []string {
	out := paths[:0:0]
	for _, p := range paths {
		if !exclude[p] {
			out = append(out, p)
		}
	}
	return out
}

// recentTracker remembers the last N selected files so they are not replayed
// too soon. A window of 0 disables spacing.
type recentTracker struct {
	window int
	order  []string
	set    map[string]int
}

func newRecentTracker(window int) *recentTracker {
	return &recentTracker{window: window, set: map[string]int{}}
}

func (r *recentTracker) has(p string) bool {
	if r.window <= 0 {
		return false
	}
	return r.set[p] > 0
}

func (r *recentTracker) add(p string) {
	if r.window <= 0 {
		return
	}
	r.order = append(r.order, p)
	r.set[p]++
	if len(r.order) > r.window {
		old := r.order[0]
		r.order = r.order[1:]
		if r.set[old]--; r.set[old] <= 0 {
			delete(r.set, old)
		}
	}
}
