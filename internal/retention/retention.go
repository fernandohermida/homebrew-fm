// Package retention applies post-play housekeeping: after a playlist has played,
// each played file is disposed of by source, per-feed and backup pools are
// trimmed to their caps, and feeds with a retain limit are pruned to the newest
// N episodes.
package retention

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/library"
)

// Retainer applies retention rules to a runtime library.
type Retainer struct {
	Lib    *library.Library
	Cfg    *config.Config
	Logger *slog.Logger
	now    func() time.Time
}

// New returns a Retainer.
func New(lib *library.Library, cfg *config.Config, logger *slog.Logger) *Retainer {
	if logger == nil {
		logger = slog.Default()
	}
	return &Retainer{Lib: lib, Cfg: cfg, Logger: logger, now: time.Now}
}

// Apply runs the full post-play retention pass for the given played files.
func (r *Retainer) Apply(played []string) error {
	for _, p := range played {
		r.disposePlayed(p)
	}
	r.pruneFeedRetains()
	r.trimPerFeed(library.DirDailyShow, r.Cfg.Retention.MaxDailyPerFeed)
	r.trimPerFeed(library.DirWeeklyShow, r.Cfg.Retention.MaxWeeklyPerFeed)
	r.trimFlat(library.DirBackupDaily, r.Cfg.Retention.MaxBackupDaily)
	r.trimFlat(library.DirBackupWeekly, r.Cfg.Retention.MaxBackupWeekly)
	return nil
}

// disposePlayed implements the per-source disposition rules:
//   - dailyshow  -> delete (consumed)
//   - weeklyshow -> move to backupweekly (demoted for reuse)
//   - backup*    -> touch (rotated to the back of the freshness queue)
//
// News and library files (music/jingles/eggs) are intentionally left in place.
func (r *Retainer) disposePlayed(path string) {
	if _, err := os.Stat(path); err != nil {
		return // already gone
	}
	switch r.topDir(path) {
	case library.DirDailyShow:
		if err := os.Remove(path); err != nil {
			r.Logger.Warn("retention: delete daily failed", "file", path, "err", err)
		} else {
			r.Logger.Info("retention: deleted played daily show", "file", filepath.Base(path))
		}
	case library.DirWeeklyShow:
		dest := r.Lib.Path(library.DirBackupWeekly, filepath.Base(path))
		if err := moveFile(path, dest); err != nil {
			r.Logger.Warn("retention: demote weekly failed", "file", path, "err", err)
		} else {
			r.Logger.Info("retention: demoted weekly show to backup", "file", filepath.Base(path))
		}
	case library.DirBackupDaily, library.DirBackupWeekly:
		now := r.now()
		if err := os.Chtimes(path, now, now); err != nil {
			r.Logger.Warn("retention: rotate backup failed", "file", path, "err", err)
		}
	}
}

// pruneFeedRetains keeps only the newest Retain episodes for each feed that
// sets a positive retain (generalises the old "keep newest bulletin" rule).
func (r *Retainer) pruneFeedRetains() {
	for _, f := range r.Cfg.Feeds {
		if f.Retain <= 0 {
			continue
		}
		dir, err := r.Lib.FeedDir(f.Category, f.Name)
		if err != nil {
			continue
		}
		files := audioByAge(dir) // oldest first
		excess := len(files) - f.Retain
		for i := 0; i < excess; i++ {
			r.remove(files[i].path, "retention: pruned feed to retain limit", "feed", f.Name)
		}
	}
}

// trimPerFeed enforces a per-feed cap across every feed subdirectory of a
// category directory.
func (r *Retainer) trimPerFeed(categoryDir string, limit int) {
	root := r.Lib.Path(categoryDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		files := audioByAge(filepath.Join(root, e.Name()))
		for i := 0; i < len(files)-limit; i++ {
			r.remove(files[i].path, "retention: trimmed feed to cap", "feed", e.Name())
		}
	}
}

// trimFlat enforces a cap across a single (flat) backup pool.
func (r *Retainer) trimFlat(dir string, limit int) {
	files := audioByAge(r.Lib.Path(dir))
	for i := 0; i < len(files)-limit; i++ {
		r.remove(files[i].path, "retention: trimmed backup to cap", "dir", dir)
	}
}

func (r *Retainer) remove(path, msg string, args ...any) {
	if err := os.Remove(path); err != nil {
		r.Logger.Warn(msg+" (failed)", append(args, "file", path, "err", err)...)
		return
	}
	r.Logger.Info(msg, append(args, "file", filepath.Base(path))...)
}

// topDir returns the first path segment of path relative to the library base,
// or "" if path is not under the base.
func (r *Retainer) topDir(path string) string {
	rel, err := filepath.Rel(r.Lib.Base, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	if i := strings.IndexAny(rel, `/\`); i >= 0 {
		return rel[:i]
	}
	return rel
}

type agedFile struct {
	path string
	mod  time.Time
}

// audioByAge returns audio files under dir, oldest modification time first.
func audioByAge(dir string) []agedFile {
	var out []agedFile
	_ = filepath.WalkDir(dir, func(p string, de fs.DirEntry, err error) error {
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
	sort.Slice(out, func(i, j int) bool { return out[i].mod.Before(out[j].mod) })
	return out
}

// moveFile renames src to dest, replacing dest if it exists (so the rename
// works on Windows too, where os.Rename will not overwrite).
func moveFile(src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dest)
	if err := os.Rename(src, dest); err != nil {
		return fmt.Errorf("move %s -> %s: %w", src, dest, err)
	}
	return nil
}
