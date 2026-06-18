package fetch

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/fernandohermida/homebrew-fm/internal/feeds"
)

func quietDownloader() *Downloader {
	d := NewDownloader(slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.Retries = 2
	return d
}

func TestSyncDownloadsAndDedups(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		io.WriteString(w, "audio-bytes")
	}))
	defer srv.Close()

	dir := t.TempDir()
	ep := feeds.Episode{URL: srv.URL + "/media.mp3", Key: "ep-1"}
	d := quietDownloader()

	res, err := d.Sync(context.Background(), dir, []feeds.Episode{ep})
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(res) != 1 || res[0].Err != nil || res[0].Skipped {
		t.Fatalf("unexpected first result: %+v", res[0])
	}
	if _, err := os.Stat(res[0].Path); err != nil {
		t.Fatalf("downloaded file missing: %v", err)
	}
	// No leftover .part file.
	if _, err := os.Stat(res[0].Path + ".part"); !os.IsNotExist(err) {
		t.Error(".part file was not cleaned up")
	}

	// Second sync: the seen log must prevent a re-download.
	res2, err := d.Sync(context.Background(), dir, []feeds.Episode{ep})
	if err != nil {
		t.Fatalf("Sync 2: %v", err)
	}
	if !res2[0].Skipped {
		t.Error("second sync should skip already-seen episode")
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("server hit %d times, want 1 (dedup failed)", got)
	}
}

func TestSyncSkipsAfterDeletion(t *testing.T) {
	// Even if the file is later deleted (as retention does for played dailies),
	// the seen log must stop it being re-downloaded.
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		io.WriteString(w, "audio")
	}))
	defer srv.Close()

	dir := t.TempDir()
	ep := feeds.Episode{URL: srv.URL + "/a.mp3", Key: "ep-x"}
	d := quietDownloader()

	res, _ := d.Sync(context.Background(), dir, []feeds.Episode{ep})
	if err := os.Remove(res[0].Path); err != nil {
		t.Fatalf("remove: %v", err)
	}

	res2, _ := d.Sync(context.Background(), dir, []feeds.Episode{ep})
	if !res2[0].Skipped {
		t.Error("deleted-but-seen episode should be skipped")
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Errorf("server hit %d times, want 1", got)
	}
}

func TestSyncAdoptsExistingFile(t *testing.T) {
	// A file already on disk (first run after the rewrite, no seen log) is
	// adopted rather than re-downloaded.
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		io.WriteString(w, "audio")
	}))
	defer srv.Close()

	dir := t.TempDir()
	ep := feeds.Episode{URL: srv.URL + "/b.mp3", Key: "ep-y"}
	if err := os.WriteFile(filepath.Join(dir, ep.Filename()), []byte("old"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	res, _ := quietDownloader().Sync(context.Background(), dir, []feeds.Episode{ep})
	if !res[0].Skipped {
		t.Error("existing file should be adopted (skipped)")
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Errorf("server hit %d times, want 0", got)
	}
}

func TestDownloadRetriesThenFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	dir := t.TempDir()
	ep := feeds.Episode{URL: srv.URL + "/x.mp3", Key: "ep-fail"}
	d := quietDownloader()
	d.Backoff = 0

	res, err := d.Sync(context.Background(), dir, []feeds.Episode{ep})
	if err != nil {
		t.Fatalf("Sync returned batch error: %v", err)
	}
	if res[0].Err == nil {
		t.Error("expected per-episode error on persistent 500")
	}
}
