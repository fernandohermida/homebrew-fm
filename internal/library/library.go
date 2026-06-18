// Package library models the on-disk ~/radio runtime layout: the fixed set of
// content directories, the feed-category -> directory contract, and the
// timestamp-renaming scheme used for freshly downloaded episodes. It is the
// single place that knows how files are organised, so every other package
// asks it for paths rather than hard-coding "dailyshow" etc.
package library

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
)

// Top-level directory names under base_dir.
const (
	DirDailyShow        = "dailyshow"
	DirWeeklyShow       = "weeklyshow"
	DirBackupDaily      = "backupdaily"
	DirBackupWeekly     = "backupweekly"
	DirNews             = "news"
	DirMusic            = "music"
	DirMaintenanceMusic = "maintenance_music"
	DirJingles          = "jingles"
	DirEggs             = "eggs"
	DirPlaylists        = "playlists"
	DirLogs             = "logs"
)

// PlaylistFile is the generated loop playlist, relative to DirPlaylists.
const PlaylistFile = "loop.m3u"

// contentDirs are created by EnsureLayout and are the directories radiod reads
// from or writes to. Content libraries the user manages (music, jingles, eggs,
// maintenance_music) are included so the tree is complete on first run.
var contentDirs = []string{
	DirDailyShow, DirWeeklyShow, DirBackupDaily, DirBackupWeekly,
	DirNews, DirMusic, DirMaintenanceMusic, DirJingles, DirEggs,
	DirPlaylists, DirLogs,
}

// audioExts is the set of extensions treated as playable media.
var audioExts = map[string]bool{
	".mp3": true, ".m4a": true, ".flac": true, ".aac": true,
	".ogg": true, ".opus": true, ".wav": true, ".webm": true,
}

// externalMergeable is the set of user-managed content dirs that are also read
// from the external media root (when one is configured). Feed-driven and
// generated dirs are deliberately excluded.
var externalMergeable = map[string]bool{
	DirMusic: true, DirJingles: true, DirEggs: true,
}

// Library resolves paths within a single base directory, optionally augmented by
// an external media root (a USB/SD mount) whose music/jingles/eggs subdirectories
// are merged in.
type Library struct {
	Base string
	// External, when non-empty, is an already-expanded absolute path to removable
	// media (USB/SD). Its music/, jingles/ and eggs/ subdirectories are scanned
	// alongside the matching base directories. It may not exist at runtime (no
	// media plugged in); callers tolerate a missing root.
	External string
}

// New returns a Library rooted at base (an already-expanded absolute path).
func New(base string) *Library { return &Library{Base: base} }

// Path joins elements onto the base directory.
func (l *Library) Path(elem ...string) string {
	return filepath.Join(append([]string{l.Base}, elem...)...)
}

// Roots returns the directories to scan for a given top-level content dir: always
// <base>/dir, plus <external>/dir when an external media root is configured and
// dir is one of the user-managed libraries (music/jingles/eggs).
func (l *Library) Roots(dir string) []string {
	roots := []string{l.Path(dir)}
	if l.External != "" && externalMergeable[dir] {
		roots = append(roots, filepath.Join(l.External, dir))
	}
	return roots
}

// CategoryDir maps a feed category to its top-level directory name.
func CategoryDir(c config.Category) (string, error) {
	switch c {
	case config.CategoryNews:
		return DirNews, nil
	case config.CategoryDailyShow:
		return DirDailyShow, nil
	case config.CategoryWeeklyShow:
		return DirWeeklyShow, nil
	}
	return "", fmt.Errorf("no directory for category %q", c)
}

// FeedDir returns the absolute directory a feed's episodes are stored in:
// <base>/<categoryDir>/<feedName>.
func (l *Library) FeedDir(c config.Category, name string) (string, error) {
	dir, err := CategoryDir(c)
	if err != nil {
		return "", err
	}
	return l.Path(dir, name), nil
}

// PlaylistPath is the absolute path of the generated loop playlist.
func (l *Library) PlaylistPath() string {
	return l.Path(DirPlaylists, PlaylistFile)
}

// EnsureLayout creates every content directory if missing.
func (l *Library) EnsureLayout() error {
	for _, d := range contentDirs {
		if err := os.MkdirAll(l.Path(d), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	return nil
}

// IsAudio reports whether path has a recognised media extension.
func IsAudio(path string) bool {
	return audioExts[strings.ToLower(filepath.Ext(path))]
}

// stampPattern matches a name that already carries a _YYYYMMDD-HHMMSS_ stamp,
// so re-stamping is idempotent (a name that already has a stamp is left as-is).
var stampPattern = regexp.MustCompile(`_\d{8}-\d{6}_`)

// IsStamped reports whether base name already contains a timestamp stamp.
func IsStamped(name string) bool {
	return stampPattern.MatchString(name)
}

// StampedName inserts a uniqueness stamp before the extension:
//
//	episode.mp3 -> episode_20060102-150405_4242.mp3
//
// It is pure (time and rand are passed in) for testability, and a no-op if the
// name is already stamped.
func StampedName(name string, now time.Time, rand int) string {
	if IsStamped(name) {
		return name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	return fmt.Sprintf("%s_%s_%d%s", stem, now.Format("20060102-150405"), rand, ext)
}
