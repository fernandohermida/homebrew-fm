// Package nowplaying derives "now playing" metadata for a media file: the RDS
// Program Service (station name) and RadioText (current item) strings that the
// PiFmRds backend pushes to the radio display. Keeping the mapping here means
// the playlist's knowledge of what is playing is reused rather than guessed.
package nowplaying

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/fernandohermida/homebrew-fm/internal/library"
)

// RDS field limits.
const (
	MaxPS   = 8  // Program Service (station name)
	MaxText = 64 // RadioText
)

// Info is the now-playing metadata for one track.
type Info struct {
	PS   string // station name, <= MaxPS
	Text string // "Now: <label>", <= MaxText
	// Label is the un-truncated human description, useful for structured logs.
	Label string
}

// stampSuffix matches the _YYYYMMDD-HHMMSS_<rand> and trailing _<hash> suffixes
// added when files are stored, so they are removed from display labels.
var stampSuffix = regexp.MustCompile(`_\d{8}-\d{6}_\d+$|_[0-9a-f]{8}$`)

// For builds Info for the media file at path within lib. station is the
// configured RDS station name. Show/news labels use the feed (parent directory)
// name; library files (music/jingles/eggs) use the cleaned file name.
func For(path string, lib *library.Library, station string) Info {
	label := label(path, lib)
	return Info{
		PS:    truncate(strings.ToUpper(strings.TrimSpace(station)), MaxPS),
		Text:  truncate("Now: "+label, MaxText),
		Label: label,
	}
}

func label(path string, lib *library.Library) string {
	rel, err := filepath.Rel(lib.Base, path)
	if err == nil && !strings.HasPrefix(rel, "..") {
		segs := strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' })
		if len(segs) >= 3 {
			// <category>/<feed>/<file> — name it by feed.
			switch segs[0] {
			case library.DirDailyShow, library.DirWeeklyShow, library.DirNews:
				return humanize(segs[1])
			}
		}
	}
	return humanize(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

func humanize(s string) string {
	s = stampSuffix.ReplaceAllString(s, "")
	s = strings.NewReplacer("_", " ", "-", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n])
}
