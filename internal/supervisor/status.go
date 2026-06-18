package supervisor

import (
	"sync"
	"time"
)

// Phase names the half of the PLAY <-> MAINTAIN cycle the supervisor is in.
type Phase string

const (
	PhaseStarting Phase = "STARTING"
	PhasePlay     Phase = "PLAY"
	PhaseMaintain Phase = "MAINTAIN"
)

// Status is a thread-safe snapshot of what the supervisor is doing right now,
// exposed to the web UI. It is updated at the same points the supervisor logs,
// so it adds visibility without changing behaviour. The zero value is ready to
// use; pass the same *Status to the Supervisor and the web server.
type Status struct {
	mu          sync.RWMutex
	phase       Phase
	nowPlaying  string // human label of the current track
	rdsText     string // RDS radiotext that would be transmitted
	playlistLen int
	lastError   string
	updatedAt   time.Time
}

// NewStatus returns a Status in the STARTING phase.
func NewStatus() *Status {
	return &Status{phase: PhaseStarting, updatedAt: time.Now()}
}

// Snapshot is a plain, copyable view of Status for JSON encoding.
type Snapshot struct {
	Phase       Phase     `json:"phase"`
	NowPlaying  string    `json:"now_playing"`
	RDSText     string    `json:"rds_text"`
	PlaylistLen int       `json:"playlist_len"`
	LastError   string    `json:"last_error"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (s *Status) setPhase(p Phase) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.phase = p
	s.updatedAt = time.Now()
	s.mu.Unlock()
}

func (s *Status) setNowPlaying(label, rdsText string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.nowPlaying = label
	s.rdsText = rdsText
	s.updatedAt = time.Now()
	s.mu.Unlock()
}

func (s *Status) setPlaylistLen(n int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.playlistLen = n
	s.updatedAt = time.Now()
	s.mu.Unlock()
}

func (s *Status) setError(msg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.lastError = msg
	s.updatedAt = time.Now()
	s.mu.Unlock()
}

// Snapshot returns a consistent copy of the current status.
func (s *Status) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{Phase: PhaseStarting}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Snapshot{
		Phase:       s.phase,
		NowPlaying:  s.nowPlaying,
		RDSText:     s.rdsText,
		PlaylistLen: s.playlistLen,
		LastError:   s.lastError,
		UpdatedAt:   s.updatedAt,
	}
}
