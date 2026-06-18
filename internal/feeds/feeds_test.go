package feeds

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mmcdole/gofeed"
)

func TestEpisodesFromFeed(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "sample.xml"))
	if err != nil {
		t.Fatalf("read sample: %v", err)
	}
	feed, err := gofeed.NewParser().ParseString(string(data))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	eps := episodesFromFeed(feed)

	// The image-only item is dropped; two audio items remain.
	if len(eps) != 2 {
		t.Fatalf("got %d episodes, want 2", len(eps))
	}
	if eps[0].Title != "Episode Two" {
		t.Errorf("first episode title = %q", eps[0].Title)
	}
	if eps[0].Key != "tag:example.com,2024:ep2" {
		t.Errorf("first episode key = %q, want GUID", eps[0].Key)
	}
	if eps[0].Published.IsZero() {
		t.Error("expected a parsed published date")
	}
}

func TestEpisodeFilenameStableAndDistinct(t *testing.T) {
	// Two episodes share the generic media URL but differ by Key: filenames
	// must be deterministic per-episode yet distinct from each other.
	a := Episode{URL: "https://x/media.mp3", Key: "ep-a"}
	b := Episode{URL: "https://x/media.mp3", Key: "ep-b"}

	if a.Filename() != a.Filename() {
		t.Error("Filename not deterministic")
	}
	if a.Filename() == b.Filename() {
		t.Errorf("distinct episodes share filename %q", a.Filename())
	}
	for _, f := range []string{a.Filename(), b.Filename()} {
		if filepath.Ext(f) != ".mp3" {
			t.Errorf("filename %q lost .mp3 extension", f)
		}
	}
}

func TestEpisodeFilenameQueryAndExt(t *testing.T) {
	ep := Episode{URL: "https://x/path/show.mp3?api_key=secret", Key: "k1"}
	got := ep.Filename()
	if filepath.Ext(got) != ".mp3" {
		t.Errorf("filename %q should keep .mp3", got)
	}
	if want := "show_"; got[:len(want)] != want {
		t.Errorf("filename %q should start with %q", got, want)
	}
}
