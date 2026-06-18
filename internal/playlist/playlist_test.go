package playlist

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/library"
)

// fixture creates a runtime tree and returns a Builder with a deterministic RNG.
func fixture(t *testing.T, blocks []config.Block, noRepeat int) (*Builder, *library.Library) {
	t.Helper()
	base := t.TempDir()
	lib := library.New(base)
	if err := lib.EnsureLayout(); err != nil {
		t.Fatalf("layout: %v", err)
	}
	cfg := &config.Config{Playlist: config.Playlist{Blocks: blocks, NoRepeatWithin: noRepeat}}
	b := &Builder{Lib: lib, Cfg: cfg, Rand: rand.New(rand.NewSource(1))}
	return b, lib
}

func touch(t *testing.T, path string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mod.IsZero() {
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildExpandsBlocksAndWritesFile(t *testing.T) {
	b, lib := fixture(t, []config.Block{config.BlockMusic, config.BlockJingle}, 0)
	touch(t, lib.Path(library.DirMusic, "song.mp3"), time.Time{})
	touch(t, lib.Path(library.DirJingles, "id.mp3"), time.Time{})

	out, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("got %d entries, want 2: %v", len(out), out)
	}
	// loop.m3u on disk matches returned paths.
	data, err := os.ReadFile(lib.PlaylistPath())
	if err != nil {
		t.Fatalf("read playlist: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Errorf("playlist file has %d lines, want 2", len(lines))
	}
}

func TestBuildSkipsEmptyBlock(t *testing.T) {
	// NEWS has no files; it should be skipped, not error.
	b, lib := fixture(t, []config.Block{config.BlockNews, config.BlockMusic}, 0)
	touch(t, lib.Path(library.DirMusic, "song.mp3"), time.Time{})

	out, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(out) != 1 || filepath.Base(out[0]) != "song.mp3" {
		t.Errorf("got %v, want [song.mp3]", out)
	}
}

func TestListAudioMergesExternalAndNestedAlbums(t *testing.T) {
	base := t.TempDir()
	ext := t.TempDir()
	lib := library.New(base)
	if err := lib.EnsureLayout(); err != nil {
		t.Fatalf("layout: %v", err)
	}

	// A built-in track, plus an external single and a nested album folder.
	touch(t, lib.Path(library.DirMusic, "builtin.mp3"), time.Time{})
	touch(t, filepath.Join(ext, library.DirMusic, "ext-single.mp3"), time.Time{})
	touch(t, filepath.Join(ext, library.DirMusic, "Some Album", "01 track.mp3"), time.Time{})
	touch(t, filepath.Join(ext, library.DirMusic, "Some Album", "02 track.mp3"), time.Time{})

	// Without an external root, only the built-in track is seen.
	if got := ListAudio(lib, library.DirMusic); len(got) != 1 {
		t.Fatalf("without external: got %d tracks, want 1: %v", len(got), got)
	}

	// With the external root, both libraries merge and album subfolders flatten in.
	lib.External = ext
	got := ListAudio(lib, library.DirMusic)
	names := map[string]bool{}
	for _, p := range got {
		names[filepath.Base(p)] = true
	}
	for _, want := range []string{"builtin.mp3", "ext-single.mp3", "01 track.mp3", "02 track.mp3"} {
		if !names[want] {
			t.Errorf("merged listing missing %q; got %v", want, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("merged listing has %d tracks, want 4: %v", len(got), got)
	}
}

func TestPickShowPrefersFreshThenOldestBackup(t *testing.T) {
	b, lib := fixture(t, nil, 0)
	// One fresh daily episode plus two backups of differing age.
	touch(t, lib.Path(library.DirDailyShow, "FeedA", "fresh.mp3"), time.Time{})
	old := time.Now().Add(-48 * time.Hour)
	newer := time.Now().Add(-1 * time.Hour)
	touch(t, lib.Path(library.DirBackupWeekly, "older.mp3"), old)
	touch(t, lib.Path(library.DirBackupDaily, "newer.mp3"), newer)

	recent := newRecentTracker(0)
	used := map[string]bool{}

	// First SHOW: the fresh episode wins.
	if got := b.pickShow(recent, used); filepath.Base(got) != "fresh.mp3" {
		t.Fatalf("first show = %q, want fresh.mp3", got)
	}
	// Second SHOW: fresh is used up, so oldest backup wins.
	if got := b.pickShow(recent, used); filepath.Base(got) != "older.mp3" {
		t.Fatalf("second show = %q, want older.mp3 (oldest backup)", got)
	}
	// Third SHOW: remaining backup.
	if got := b.pickShow(recent, used); filepath.Base(got) != "newer.mp3" {
		t.Fatalf("third show = %q, want newer.mp3", got)
	}
}

func TestNoRepeatWindowSpacesReplays(t *testing.T) {
	// Two music files, window of 1: consecutive picks must alternate.
	blocks := []config.Block{config.BlockMusic, config.BlockMusic, config.BlockMusic, config.BlockMusic}
	b, lib := fixture(t, blocks, 1)
	touch(t, lib.Path(library.DirMusic, "a.mp3"), time.Time{})
	touch(t, lib.Path(library.DirMusic, "b.mp3"), time.Time{})

	out, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for i := 1; i < len(out); i++ {
		if out[i] == out[i-1] {
			t.Errorf("entries %d and %d repeat within window: %s", i-1, i, out[i])
		}
	}
}
