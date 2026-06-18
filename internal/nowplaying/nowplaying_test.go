package nowplaying

import (
	"path/filepath"
	"testing"

	"github.com/fernandohermida/homebrew-fm/internal/library"
)

func TestForShowUsesFeedName(t *testing.T) {
	lib := library.New("/srv/radio")
	path := filepath.Join("/srv/radio", library.DirDailyShow, "Guardian_Today_In_Focus", "episode_20240102-100000_42.mp3")
	info := For(path, lib, "KITCHEN")

	if info.PS != "KITCHEN" {
		t.Errorf("PS = %q, want KITCHEN", info.PS)
	}
	if info.Label != "Guardian Today In Focus" {
		t.Errorf("Label = %q, want humanized feed name", info.Label)
	}
	if info.Text != "Now: Guardian Today In Focus" {
		t.Errorf("Text = %q", info.Text)
	}
}

func TestForMusicUsesFilename(t *testing.T) {
	lib := library.New("/srv/radio")
	path := filepath.Join("/srv/radio", library.DirMusic, "The_Best_Song.mp3")
	info := For(path, lib, "KITCHEN")
	if info.Label != "The Best Song" {
		t.Errorf("Label = %q, want 'The Best Song'", info.Label)
	}
}

func TestTruncation(t *testing.T) {
	lib := library.New("/srv/radio")
	path := filepath.Join("/srv/radio", library.DirMusic, "x.mp3")
	info := For(path, lib, "TOOLONGSTATION")
	if len(info.PS) > MaxPS {
		t.Errorf("PS %q exceeds %d", info.PS, MaxPS)
	}
	if len(info.Text) > MaxText {
		t.Errorf("Text len %d exceeds %d", len(info.Text), MaxText)
	}
}

func TestRDSCommandsHelper(t *testing.T) {
	// Exercised via the output package; here just confirm field shape.
	info := For(filepath.Join("/srv/radio", "music", "a.mp3"), library.New("/srv/radio"), "KIT")
	if info.PS == "" || info.Text == "" {
		t.Errorf("expected populated PS/Text, got %+v", info)
	}
}
