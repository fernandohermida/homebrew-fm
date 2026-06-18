// Package fetch downloads feed episodes to disk. Downloads are atomic
// (.part + rename), retried with backoff, and de-duplicated via a persistent
// per-feed "seen" log so an episode that was played and deleted by retention is
// not fetched again.
package fetch

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/feeds"
)

const (
	// seenFile records episode Keys already downloaded into a feed directory.
	seenFile     = ".downloaded"
	userAgent    = "Mozilla/5.0 (radiod)"
	defaultTries = 3
)

// Downloader fetches episode media files.
type Downloader struct {
	Client    *http.Client
	UserAgent string
	Retries   int           // attempts per episode (default 3)
	Backoff   time.Duration // base backoff between attempts (default 5s)
	Logger    *slog.Logger
}

// NewDownloader returns a Downloader with sensible HTTP timeouts mirroring the
// old curl flags (~20s connect, 30m overall).
func NewDownloader(logger *slog.Logger) *Downloader {
	if logger == nil {
		logger = slog.Default()
	}
	transport := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 20 * time.Second}).DialContext,
		TLSHandshakeTimeout: 20 * time.Second,
	}
	return &Downloader{
		Client:    &http.Client{Transport: transport, Timeout: 30 * time.Minute},
		UserAgent: userAgent,
		Retries:   defaultTries,
		Backoff:   5 * time.Second,
		Logger:    logger,
	}
}

// Result is the outcome of attempting one episode.
type Result struct {
	Episode feeds.Episode
	Path    string // populated when downloaded
	Skipped bool   // already in the seen log
	Err     error
}

// Sync downloads every not-yet-seen episode into feedDir. It returns one Result
// per episode. Network failures are recorded per-episode and do not abort the
// batch. A successful download appends the episode Key to the feed's seen log.
func (d *Downloader) Sync(ctx context.Context, feedDir string, eps []feeds.Episode) ([]Result, error) {
	if err := os.MkdirAll(feedDir, 0o755); err != nil {
		return nil, fmt.Errorf("create feed dir %s: %w", feedDir, err)
	}
	seen, err := loadSeen(feedDir)
	if err != nil {
		return nil, err
	}

	results := make([]Result, 0, len(eps))
	for _, ep := range eps {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		if seen[ep.Key] {
			results = append(results, Result{Episode: ep, Skipped: true})
			continue
		}

		dest := filepath.Join(feedDir, ep.Filename())
		if fi, err := os.Stat(dest); err == nil && fi.Size() > 0 {
			// Present on disk but not in the seen log (e.g. first run after the
			// rewrite): adopt it without re-downloading.
			markSeen(feedDir, ep.Key, seen)
			results = append(results, Result{Episode: ep, Path: dest, Skipped: true})
			continue
		}

		if err := d.download(ctx, ep.URL, dest); err != nil {
			d.Logger.Warn("download failed", "url", ep.URL, "err", err)
			results = append(results, Result{Episode: ep, Err: err})
			continue
		}
		if err := markSeen(feedDir, ep.Key, seen); err != nil {
			d.Logger.Warn("could not record seen episode", "key", ep.Key, "err", err)
		}
		d.Logger.Info("downloaded episode", "dir", filepath.Base(feedDir), "file", filepath.Base(dest))
		results = append(results, Result{Episode: ep, Path: dest})
	}
	return results, nil
}

// download fetches url to dest atomically, retrying transient failures.
func (d *Downloader) download(ctx context.Context, url, dest string) error {
	tries := d.Retries
	if tries < 1 {
		tries = 1
	}
	var lastErr error
	for attempt := 1; attempt <= tries; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d.Backoff * time.Duration(attempt-1)):
			}
		}
		if err := d.attempt(ctx, url, dest); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return fmt.Errorf("after %d attempts: %w", tries, lastErr)
}

func (d *Downloader) attempt(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", d.UserAgent)

	resp, err := d.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http status %s", resp.Status)
	}

	part := dest + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(part)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(part)
		return err
	}
	if err := os.Rename(part, dest); err != nil {
		os.Remove(part)
		return err
	}
	return nil
}

// loadSeen reads the per-feed de-duplication log into a set.
func loadSeen(feedDir string) (map[string]bool, error) {
	seen := map[string]bool{}
	f, err := os.Open(filepath.Join(feedDir, seenFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return seen, nil
		}
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if line := sc.Text(); line != "" {
			seen[line] = true
		}
	}
	return seen, sc.Err()
}

// markSeen appends key to the feed's seen log and updates the in-memory set.
func markSeen(feedDir, key string, seen map[string]bool) error {
	if seen[key] {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(feedDir, seenFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := fmt.Fprintln(f, key); err != nil {
		return err
	}
	seen[key] = true
	return nil
}
