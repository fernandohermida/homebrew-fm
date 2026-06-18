// Package schedule implements dayparting: choosing which block rotation is
// active for the current time of day / day of week. It is inspired by the
// playlist scheduling in AzuraCast / LibreTime and realises the README wishlist
// (e.g. "just play music midnight-6am"). The first window that matches wins;
// otherwise the default rotation is used.
package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
)

// Schedule is a compiled set of dayparting windows plus a default rotation.
type Schedule struct {
	windows    []window
	defaultSet []config.Block
}

type window struct {
	days       map[time.Weekday]bool // empty => every day
	start, end int                   // minutes from midnight; [start, end)
	wrap       bool                  // true when the range crosses midnight
	blocks     []config.Block
}

// Compile parses cfg.Schedule into a Schedule, validating each window's `when`.
func Compile(cfg *config.Config) (*Schedule, error) {
	s := &Schedule{defaultSet: cfg.Playlist.Blocks}
	for i, w := range cfg.Schedule {
		win, err := parseWindow(w.When)
		if err != nil {
			return nil, fmt.Errorf("schedule[%d] (%q): %w", i, w.When, err)
		}
		win.blocks = w.Blocks
		s.windows = append(s.windows, win)
	}
	return s, nil
}

// ActiveBlocks returns the block rotation in effect at t.
func (s *Schedule) ActiveBlocks(t time.Time) []config.Block {
	for _, w := range s.windows {
		if w.matches(t) {
			return w.blocks
		}
	}
	return s.defaultSet
}

func (w window) matches(t time.Time) bool {
	if len(w.days) > 0 && !w.days[t.Weekday()] {
		// For wrapping windows the early-morning portion belongs to the day the
		// window started on; check the previous day too.
		if !(w.wrap && w.days[prevWeekday(t.Weekday())] && minutes(t) < w.end) {
			return false
		}
	}
	m := minutes(t)
	if w.wrap {
		return m >= w.start || m < w.end
	}
	return m >= w.start && m < w.end
}

func minutes(t time.Time) int { return t.Hour()*60 + t.Minute() }

func prevWeekday(d time.Weekday) time.Weekday { return (d + 6) % 7 }

// parseWindow parses forms like:
//
//	"00:00-06:00"            any day, time range
//	"mon 22:00-23:00"        a single day
//	"sat,sun 08:00-10:00"    multiple days
func parseWindow(s string) (window, error) {
	fields := strings.Fields(strings.TrimSpace(s))
	var dayPart, rangePart string
	switch len(fields) {
	case 1:
		rangePart = fields[0]
	case 2:
		dayPart, rangePart = fields[0], fields[1]
	default:
		return window{}, fmt.Errorf("expected '[days] HH:MM-HH:MM'")
	}

	days, err := parseDays(dayPart)
	if err != nil {
		return window{}, err
	}
	start, end, err := parseRange(rangePart)
	if err != nil {
		return window{}, err
	}
	return window{days: days, start: start, end: end, wrap: start >= end}, nil
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday,
	"wed": time.Wednesday, "thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

func parseDays(s string) (map[time.Weekday]bool, error) {
	if s == "" || s == "*" {
		return nil, nil
	}
	days := map[time.Weekday]bool{}
	for _, tok := range strings.Split(s, ",") {
		wd, ok := weekdays[strings.ToLower(strings.TrimSpace(tok))]
		if !ok {
			return nil, fmt.Errorf("unknown day %q (use sun..sat)", tok)
		}
		days[wd] = true
	}
	return days, nil
}

func parseRange(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return 0, 0, fmt.Errorf("time range must be HH:MM-HH:MM")
	}
	start, err := parseClock(a)
	if err != nil {
		return 0, 0, err
	}
	end, err := parseClock(b)
	if err != nil {
		return 0, 0, err
	}
	if start == end {
		return 0, 0, fmt.Errorf("empty time range %q", s)
	}
	return start, end, nil
}

func parseClock(s string) (int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, fmt.Errorf("time must be HH:MM, got %q", s)
	}
	hh, err := strconv.Atoi(h)
	if err != nil || hh < 0 || hh > 23 {
		return 0, fmt.Errorf("invalid hour in %q", s)
	}
	mm, err := strconv.Atoi(m)
	if err != nil || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("invalid minute in %q", s)
	}
	return hh*60 + mm, nil
}
