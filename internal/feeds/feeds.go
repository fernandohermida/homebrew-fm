// Package feeds parses RSS/Atom podcast feeds into a flat list of downloadable
// episodes. The messy real-world feed quirks (BBC, RNZ, Guardian) are delegated
// to gofeed.
package feeds

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/mmcdole/gofeed"

	"github.com/fernandohermida/homebrew-fm/internal/library"
)

// Episode is a single playable item from a feed.
type Episode struct {
	Title     string    // item title (may be empty)
	URL       string    // enclosure media URL
	Published time.Time // zero if the feed omitted a date
	// Key uniquely identifies the episode for de-duplication. It is the item
	// GUID when present, otherwise the media URL.
	Key string
}

// Filename returns a stable, collision-resistant file name for the episode.
// The same episode always yields the same name (so re-downloads are detected),
// while two episodes that share a generic name like "media.mp3" stay distinct
// via a short hash of their Key — removing the rename churn the old bash had.
func (e Episode) Filename() string {
	base := "episode"
	ext := ".mp3"
	if u, err := url.Parse(e.URL); err == nil {
		if b := path.Base(u.Path); b != "" && b != "/" && b != "." {
			if i := strings.LastIndex(b, "."); i > 0 {
				stem, gotExt := b[:i], b[i:]
				if library.IsAudio(b) {
					ext = strings.ToLower(gotExt)
				}
				if s := sanitize(stem); s != "" {
					base = s
				}
			} else if s := sanitize(b); s != "" {
				base = s
			}
		}
	}
	sum := sha1.Sum([]byte(e.Key))
	return fmt.Sprintf("%s_%s%s", base, hex.EncodeToString(sum[:])[:8], ext)
}

func sanitize(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_.")
}

// Parser fetches and parses feeds.
type Parser struct {
	fp *gofeed.Parser
}

// NewParser returns a Parser that fetches with the given HTTP client.
func NewParser(client *http.Client) *Parser {
	fp := gofeed.NewParser()
	if client != nil {
		fp.Client = client
	}
	return &Parser{fp: fp}
}

// Fetch retrieves feedURL and returns its episodes (those with a media URL),
// newest first.
func (p *Parser) Fetch(ctx context.Context, feedURL string) ([]Episode, error) {
	feed, err := p.fp.ParseURLWithContext(feedURL, ctx)
	if err != nil {
		return nil, fmt.Errorf("parse feed %s: %w", feedURL, err)
	}
	return episodesFromFeed(feed), nil
}

// episodesFromFeed converts a parsed feed into episodes. Kept separate from the
// network call so it can be unit-tested against saved sample feeds.
func episodesFromFeed(feed *gofeed.Feed) []Episode {
	eps := make([]Episode, 0, len(feed.Items))
	for _, item := range feed.Items {
		media := mediaURL(item)
		if media == "" {
			continue
		}
		key := item.GUID
		if key == "" {
			key = media
		}
		var pub time.Time
		if item.PublishedParsed != nil {
			pub = *item.PublishedParsed
		} else if item.UpdatedParsed != nil {
			pub = *item.UpdatedParsed
		}
		eps = append(eps, Episode{
			Title:     strings.TrimSpace(item.Title),
			URL:       media,
			Published: pub,
			Key:       key,
		})
	}
	return eps
}

// mediaURL picks the best audio enclosure for an item. An enclosure that is
// audio by MIME type or by URL extension is preferred. An enclosure with an
// unknown (empty) type is accepted as a fallback, since some feeds (e.g. BBC
// mediaselector redirects) serve audio without a type or extension. Enclosures
// with an explicit non-audio type (image/video/...) are ignored.
func mediaURL(item *gofeed.Item) string {
	var fallback string
	for _, e := range item.Enclosures {
		if e.URL == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(e.Type), "audio") || isAudioURL(e.URL) {
			return e.URL
		}
		if e.Type == "" && fallback == "" {
			fallback = e.URL
		}
	}
	return fallback
}

func isAudioURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return library.IsAudio(u.Path)
}
