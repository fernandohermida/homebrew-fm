package retention

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/library"
)

func newRetainer(t *testing.T, cfg *config.Config) (*Retainer, *library.Library) {
	t.Helper()
	lib := library.New(t.TempDir())
	if err := lib.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	r := New(lib, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r, lib
}

func mk(t *testing.T, path string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		_ = os.Chtimes(path, mod, mod)
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func defaultRetention() config.Retention {
	return config.Retention{MaxDailyPerFeed: 5, MaxWeeklyPerFeed: 8, MaxBackupDaily: 25, MaxBackupWeekly: 50}
}

func TestDisposePlayed(t *testing.T) {
	r, lib := newRetainer(t, &config.Config{Retention: defaultRetention()})

	daily := lib.Path(library.DirDailyShow, "FeedA", "d.mp3")
	weekly := lib.Path(library.DirWeeklyShow, "FeedB", "w.mp3")
	backup := lib.Path(library.DirBackupDaily, "b.mp3")
	old := time.Now().Add(-72 * time.Hour)
	mk(t, daily, time.Time{})
	mk(t, weekly, time.Time{})
	mk(t, backup, old)

	if err := r.Apply([]string{daily, weekly, backup}); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// Daily deleted.
	if exists(daily) {
		t.Error("played daily should be deleted")
	}
	// Weekly demoted to backupweekly.
	if exists(weekly) {
		t.Error("played weekly should be moved out of weeklyshow")
	}
	if !exists(lib.Path(library.DirBackupWeekly, "w.mp3")) {
		t.Error("played weekly should land in backupweekly")
	}
	// Backup touched (mod time bumped to ~now).
	fi, err := os.Stat(backup)
	if err != nil {
		t.Fatalf("backup gone: %v", err)
	}
	if time.Since(fi.ModTime()) > time.Minute {
		t.Error("played backup should be touched to ~now")
	}
}

func TestTrimPerFeedKeepsNewest(t *testing.T) {
	cfg := &config.Config{Retention: defaultRetention()}
	cfg.Retention.MaxDailyPerFeed = 2
	r, lib := newRetainer(t, cfg)

	base := time.Now().Add(-100 * time.Hour)
	for i, name := range []string{"oldest.mp3", "mid.mp3", "newest.mp3"} {
		mk(t, lib.Path(library.DirDailyShow, "FeedA", name), base.Add(time.Duration(i)*time.Hour))
	}

	if err := r.Apply(nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if exists(lib.Path(library.DirDailyShow, "FeedA", "oldest.mp3")) {
		t.Error("oldest should be trimmed")
	}
	if !exists(lib.Path(library.DirDailyShow, "FeedA", "mid.mp3")) ||
		!exists(lib.Path(library.DirDailyShow, "FeedA", "newest.mp3")) {
		t.Error("two newest should be kept")
	}
}

func TestPruneFeedRetain(t *testing.T) {
	cfg := &config.Config{
		Retention: defaultRetention(),
		Feeds: []config.Feed{
			{URL: "https://x/n.xml", Category: config.CategoryNews, Name: "RNZ", Retain: 1},
		},
	}
	r, lib := newRetainer(t, cfg)

	base := time.Now().Add(-10 * time.Hour)
	mk(t, lib.Path(library.DirNews, "RNZ", "old.mp3"), base)
	mk(t, lib.Path(library.DirNews, "RNZ", "new.mp3"), base.Add(time.Hour))

	if err := r.Apply(nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if exists(lib.Path(library.DirNews, "RNZ", "old.mp3")) {
		t.Error("older news bulletin should be pruned (retain=1)")
	}
	if !exists(lib.Path(library.DirNews, "RNZ", "new.mp3")) {
		t.Error("newest news bulletin should be kept")
	}
}

func TestSeenLogNotTrimmed(t *testing.T) {
	// The .downloaded marker is not audio and must survive trimming.
	cfg := &config.Config{Retention: defaultRetention()}
	cfg.Retention.MaxDailyPerFeed = 1
	r, lib := newRetainer(t, cfg)

	feed := lib.Path(library.DirDailyShow, "FeedA")
	mk(t, filepath.Join(feed, "a.mp3"), time.Now().Add(-2*time.Hour))
	mk(t, filepath.Join(feed, "b.mp3"), time.Now().Add(-1*time.Hour))
	mk(t, filepath.Join(feed, ".downloaded"), time.Time{})

	if err := r.Apply(nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !exists(filepath.Join(feed, ".downloaded")) {
		t.Error(".downloaded marker must not be trimmed")
	}
}
