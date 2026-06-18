package schedule

import (
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
)

func at(weekday time.Weekday, hour, min int) time.Time {
	// 2024-01-01 is a Monday; offset to the requested weekday.
	base := time.Date(2024, 1, 1, hour, min, 0, 0, time.UTC)
	return base.AddDate(0, 0, int(weekday+6)%7)
}

func TestActiveBlocksDaypart(t *testing.T) {
	cfg := &config.Config{
		Playlist: config.Playlist{Blocks: []config.Block{config.BlockShow}},
		Schedule: []config.ScheduleWindow{
			{When: "00:00-06:00", Blocks: []config.Block{config.BlockMusic}},
		},
	}
	s, err := Compile(cfg)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	// 03:00 falls in the overnight music window.
	if got := s.ActiveBlocks(at(time.Tuesday, 3, 0)); got[0] != config.BlockMusic {
		t.Errorf("03:00 active = %v, want MUSIC window", got)
	}
	// 12:00 falls back to the default rotation.
	if got := s.ActiveBlocks(at(time.Tuesday, 12, 0)); got[0] != config.BlockShow {
		t.Errorf("12:00 active = %v, want default SHOW", got)
	}
	// 06:00 is exclusive end -> default.
	if got := s.ActiveBlocks(at(time.Tuesday, 6, 0)); got[0] != config.BlockShow {
		t.Errorf("06:00 active = %v, want default (end exclusive)", got)
	}
}

func TestDaySpecificWindow(t *testing.T) {
	cfg := &config.Config{
		Playlist: config.Playlist{Blocks: []config.Block{config.BlockShow}},
		Schedule: []config.ScheduleWindow{
			{When: "sat,sun 08:00-10:00", Blocks: []config.Block{config.BlockEgg}},
		},
	}
	s, _ := Compile(cfg)

	if got := s.ActiveBlocks(at(time.Saturday, 9, 0)); got[0] != config.BlockEgg {
		t.Errorf("Sat 09:00 = %v, want EGG", got)
	}
	if got := s.ActiveBlocks(at(time.Monday, 9, 0)); got[0] != config.BlockShow {
		t.Errorf("Mon 09:00 = %v, want default", got)
	}
}

func TestOvernightWrap(t *testing.T) {
	w, err := parseWindow("22:00-06:00")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !w.wrap {
		t.Fatal("expected wrap window")
	}
	if !w.matches(at(time.Monday, 23, 0)) {
		t.Error("23:00 should match 22:00-06:00")
	}
	if !w.matches(at(time.Monday, 2, 0)) {
		t.Error("02:00 should match 22:00-06:00")
	}
	if w.matches(at(time.Monday, 12, 0)) {
		t.Error("12:00 should not match 22:00-06:00")
	}
}

func TestParseErrors(t *testing.T) {
	for _, bad := range []string{"", "25:00-26:00", "12:00", "mon", "xyz 01:00-02:00", "01:00-01:00"} {
		if _, err := parseWindow(bad); err == nil {
			t.Errorf("parseWindow(%q) expected error", bad)
		}
	}
}
