package playlist

import (
	"math/rand"
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/library"
)

// staticSchedule always returns a fixed block set.
type staticSchedule struct{ blocks []config.Block }

func (s staticSchedule) ActiveBlocks(time.Time) []config.Block { return s.blocks }

func TestScheduleOverridesBlocks(t *testing.T) {
	b, lib := fixture(t, []config.Block{config.BlockShow}, 0)
	touch(t, lib.Path(library.DirMusic, "m.mp3"), time.Time{})
	// Schedule forces MUSIC even though default blocks say SHOW.
	b.Schedule = staticSchedule{blocks: []config.Block{config.BlockMusic}}

	out, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(out) != 1 || out[0] != lib.Path(library.DirMusic, "m.mp3") {
		t.Errorf("schedule not applied: %v", out)
	}
}

func TestWeightedBlockRespectsWeights(t *testing.T) {
	base := t.TempDir()
	lib := library.New(base)
	_ = lib.EnsureLayout()
	cfg := &config.Config{Playlist: config.Playlist{
		Weights: map[config.Block]int{config.BlockMusic: 1}, // only MUSIC eligible
	}}
	b := &Builder{Lib: lib, Cfg: cfg, Rand: rand.New(rand.NewSource(7))}

	// With only MUSIC weighted, every RANDOM draw must be MUSIC.
	for i := 0; i < 20; i++ {
		if got := b.weightedBlock(); got != config.BlockMusic {
			t.Fatalf("weightedBlock = %q, want MUSIC", got)
		}
	}
}

func TestWeightedBlockDistribution(t *testing.T) {
	cfg := &config.Config{Playlist: config.Playlist{
		Weights: map[config.Block]int{config.BlockMusic: 3, config.BlockEgg: 1},
	}}
	b := &Builder{Cfg: cfg, Rand: rand.New(rand.NewSource(1))}

	counts := map[config.Block]int{}
	for i := 0; i < 4000; i++ {
		counts[b.weightedBlock()]++
	}
	if counts[config.BlockNews] != 0 || counts[config.BlockShow] != 0 {
		t.Errorf("unweighted blocks were selected: %v", counts)
	}
	// MUSIC (weight 3) should clearly outnumber EGG (weight 1).
	if counts[config.BlockMusic] <= counts[config.BlockEgg]*2 {
		t.Errorf("weighting off: music=%d egg=%d", counts[config.BlockMusic], counts[config.BlockEgg])
	}
}

func TestRandomBlockBuildsFromWeightedSource(t *testing.T) {
	b, lib := fixture(t, []config.Block{config.BlockRandom, config.BlockRandom}, 0)
	b.Cfg.Playlist.Weights = map[config.Block]int{config.BlockMusic: 1}
	touch(t, lib.Path(library.DirMusic, "only.mp3"), time.Time{})

	out, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("got %d entries, want 2", len(out))
	}
	for _, p := range out {
		if p != lib.Path(library.DirMusic, "only.mp3") {
			t.Errorf("RANDOM resolved to %q, want the music file", p)
		}
	}
}
