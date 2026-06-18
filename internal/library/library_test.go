package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
)

func TestFeedDir(t *testing.T) {
	l := New("/srv/radio")
	cases := []struct {
		cat  config.Category
		name string
		want string
	}{
		{config.CategoryNews, "RNZ_Bulletin", filepath.Join("/srv/radio", "news", "RNZ_Bulletin")},
		{config.CategoryDailyShow, "Guardian", filepath.Join("/srv/radio", "dailyshow", "Guardian")},
		{config.CategoryWeeklyShow, "Docs", filepath.Join("/srv/radio", "weeklyshow", "Docs")},
	}
	for _, c := range cases {
		got, err := l.FeedDir(c.cat, c.name)
		if err != nil {
			t.Fatalf("FeedDir(%s,%s): %v", c.cat, c.name, err)
		}
		if got != c.want {
			t.Errorf("FeedDir(%s,%s) = %q, want %q", c.cat, c.name, got, c.want)
		}
	}
}

func TestRoots(t *testing.T) {
	// Without an external root, every dir resolves to base only.
	l := New("/srv/radio")
	for _, d := range []string{DirMusic, DirJingles, DirEggs, DirNews, DirDailyShow} {
		got := l.Roots(d)
		want := []string{filepath.Join("/srv/radio", d)}
		if len(got) != 1 || got[0] != want[0] {
			t.Errorf("Roots(%q) without external = %v, want %v", d, got, want)
		}
	}

	// With an external root, only the user-managed libraries gain a second root.
	l.External = "/mnt/radio"
	merged := map[string]bool{DirMusic: true, DirJingles: true, DirEggs: true}
	for _, d := range []string{DirMusic, DirJingles, DirEggs, DirNews, DirDailyShow, DirBackupDaily} {
		got := l.Roots(d)
		if merged[d] {
			want := []string{filepath.Join("/srv/radio", d), filepath.Join("/mnt/radio", d)}
			if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
				t.Errorf("Roots(%q) with external = %v, want %v", d, got, want)
			}
		} else {
			if len(got) != 1 || got[0] != filepath.Join("/srv/radio", d) {
				t.Errorf("Roots(%q) with external = %v, want base-only", d, got)
			}
		}
	}
}

func TestEnsureLayout(t *testing.T) {
	base := t.TempDir()
	l := New(base)
	if err := l.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	for _, d := range contentDirs {
		if fi, err := os.Stat(l.Path(d)); err != nil || !fi.IsDir() {
			t.Errorf("expected dir %q to exist", d)
		}
	}
}

func TestStampedName(t *testing.T) {
	now := time.Date(2024, 3, 1, 13, 5, 9, 0, time.UTC)
	got := StampedName("episode.mp3", now, 4242)
	want := "episode_20240301-130509_4242.mp3"
	if got != want {
		t.Errorf("StampedName = %q, want %q", got, want)
	}
	// Idempotent: an already-stamped name is returned unchanged.
	if again := StampedName(got, now, 9999); again != got {
		t.Errorf("StampedName re-applied = %q, want unchanged %q", again, got)
	}
	if !IsStamped(got) {
		t.Errorf("IsStamped(%q) = false, want true", got)
	}
	if IsStamped("episode.mp3") {
		t.Errorf("IsStamped(plain) = true, want false")
	}
}

func TestIsAudio(t *testing.T) {
	for _, p := range []string{"a.mp3", "b.MP3", "c.flac", "d.opus"} {
		if !IsAudio(p) {
			t.Errorf("IsAudio(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"a.txt", "b.rss", "c"} {
		if IsAudio(p) {
			t.Errorf("IsAudio(%q) = true, want false", p)
		}
	}
}
