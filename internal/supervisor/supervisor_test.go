package supervisor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/library"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
)

// fakeBackend records Play calls and lets a test drive the outcome and duration
// of each one.
type fakeBackend struct {
	mu      sync.Mutex
	calls   []string
	playFor time.Duration           // how long Play blocks (0 = instant)
	result  func(path string) error // per-path outcome; nil func = success
}

func (f *fakeBackend) Play(ctx context.Context, path string, _ nowplaying.Info) error {
	f.mu.Lock()
	f.calls = append(f.calls, path)
	f.mu.Unlock()
	if f.playFor > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(f.playFor):
		}
	}
	if f.result != nil {
		return f.result(path)
	}
	return nil
}

func (f *fakeBackend) Close() error { return nil }

func (f *fakeBackend) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// stubBuilder returns a canned playlist so play() can be exercised in isolation.
type stubBuilder struct {
	paths []string
	err   error
}

func (s stubBuilder) Build() ([]string, error) { return s.paths, s.err }

func newTestSupervisor(t *testing.T, be *fakeBackend, withMusic bool) *Supervisor {
	t.Helper()
	base := t.TempDir()
	lib := library.New(base)
	if err := lib.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	if withMusic {
		p := filepath.Join(base, library.DirMaintenanceMusic, "track.mp3")
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("write maintenance track: %v", err)
		}
	}
	return &Supervisor{
		Cfg:     &config.Config{},
		Lib:     lib,
		Backend: be,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Rand:    rand.New(rand.NewSource(1)),
		Status:  NewStatus(),
	}
}

func TestPlaySkipsFailedTracks(t *testing.T) {
	be := &fakeBackend{result: func(p string) error {
		if p == "b.mp3" {
			return errors.New("boom")
		}
		return nil
	}}
	s := newTestSupervisor(t, be, false)
	s.Builder = stubBuilder{paths: []string{"a.mp3", "b.mp3", "c.mp3"}}

	played := s.play(context.Background())

	if want := []string{"a.mp3", "c.mp3"}; !slices.Equal(played, want) {
		t.Errorf("played = %v, want %v", played, want)
	}
	if be.count() != 3 {
		t.Errorf("attempted %d tracks, want all 3 attempted", be.count())
	}
}

func TestPlayBuildErrorReturnsNil(t *testing.T) {
	be := &fakeBackend{}
	s := newTestSupervisor(t, be, false)
	s.Builder = stubBuilder{err: errors.New("no media")}

	if played := s.play(context.Background()); played != nil {
		t.Errorf("played = %v, want nil on build error", played)
	}
	if be.count() != 0 {
		t.Errorf("expected no Play calls when build fails, got %d", be.count())
	}
}

func TestPlayStopsOnCancel(t *testing.T) {
	be := &fakeBackend{playFor: time.Hour}
	s := newTestSupervisor(t, be, false)
	s.Builder = stubBuilder{paths: []string{"a.mp3", "b.mp3", "c.mp3"}}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	played := s.play(ctx)
	if len(played) != 0 {
		t.Errorf("played = %v, want none completed before cancel", played)
	}
	if be.count() != 1 {
		t.Errorf("attempted %d tracks, want 1 (cancelled mid-track)", be.count())
	}
}

func TestMaintenanceMusicBacksOffOnFailure(t *testing.T) {
	// Every maintenance track fails instantly; without a backoff this loop would
	// spin thousands of times. With one it should make only a handful of calls
	// over the work window.
	be := &fakeBackend{result: func(string) error { return errors.New("boom") }}
	s := newTestSupervisor(t, be, true)
	s.maintBackoff = 10 * time.Millisecond

	work := func(context.Context) { time.Sleep(120 * time.Millisecond) }
	s.playMusicWhileRunning(context.Background(), work)

	n := be.count()
	if n == 0 {
		t.Fatal("expected at least one maintenance play")
	}
	if n > 60 {
		t.Errorf("play calls = %d; backoff not limiting the loop (hot spin)", n)
	}
}

func TestMaintenanceMusicReturnsWhenWorkDone(t *testing.T) {
	be := &fakeBackend{}
	s := newTestSupervisor(t, be, false) // no maintenance music -> idle path

	start := time.Now()
	s.playMusicWhileRunning(context.Background(), func(context.Context) {
		time.Sleep(30 * time.Millisecond)
	})

	if be.count() != 0 {
		t.Errorf("expected no plays without maintenance music, got %d", be.count())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("did not return promptly when work finished (took %s)", elapsed)
	}
}

func TestMaintenanceMusicHonorsCancel(t *testing.T) {
	be := &fakeBackend{}
	s := newTestSupervisor(t, be, false)

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	done := make(chan struct{})
	go func() {
		s.playMusicWhileRunning(ctx, func(ctx context.Context) { <-ctx.Done() })
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("playMusicWhileRunning did not return after cancel")
	}
}

func TestWaitOrDone(t *testing.T) {
	s := &Supervisor{}

	// Timer elapses first: should report "keep going" (false).
	if s.waitOrDone(context.Background(), make(chan struct{}), 10*time.Millisecond) {
		t.Error("waitOrDone returned true on timer elapse, want false")
	}

	// work finished: should report "stop" (true).
	done := make(chan struct{})
	close(done)
	if !s.waitOrDone(context.Background(), done, time.Hour) {
		t.Error("waitOrDone returned false on done, want true")
	}

	// ctx cancelled (done also closed so the drain doesn't block): "stop" (true).
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if !s.waitOrDone(ctx, done, time.Hour) {
		t.Error("waitOrDone returned false on cancel, want true")
	}
}
