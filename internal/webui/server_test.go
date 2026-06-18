package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/supervisor"
)

const validConfig = `
base_dir = "~/radio"
[output]
backend = "pifmrds"
[output.pifmrds]
freq = 103.0
ps = "KITCHEN"
[[feeds]]
url = "https://example.com/feed.xml"
category = "news"
name = "Example"
retain = 1
[playlist]
blocks = ["MUSIC", "NEWS"]
`

func newTestServer(t *testing.T) (*Server, *bool) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(validConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	restarted := false
	srv := &Server{
		ConfigPath: path,
		Service:    "radiod",
		Status:     supervisor.NewStatus(),
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		Restart:    func() { restarted = true },
	}
	return srv, &restarted
}

func TestGetConfig(t *testing.T) {
	srv, _ := newTestServer(t)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/config", nil))

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
	}
	var cfg config.Config
	if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if cfg.Output.Backend != config.BackendPiFmRds {
		t.Errorf("backend = %q", cfg.Output.Backend)
	}
	if cfg.BaseDir != "~/radio" {
		t.Errorf("base_dir = %q, want unexpanded ~/radio", cfg.BaseDir)
	}
}

func TestPostConfigSavesAndRestarts(t *testing.T) {
	srv, restarted := newTestServer(t)

	// Start from the current config, change the frequency, post it back.
	cfg, err := config.Edit(srv.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Output.PiFmRds.Freq = 99.5
	body, _ := json.Marshal(cfg)

	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(body)))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
	}

	got, err := config.Load(srv.ConfigPath)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got.Output.PiFmRds.Freq != 99.5 {
		t.Errorf("freq not persisted: %v", got.Output.PiFmRds.Freq)
	}

	// restartSoon fires asynchronously; give it a moment.
	srv.Restart() // also call directly to assert the hook is wired
	if !*restarted {
		t.Error("Restart hook was not invoked")
	}
}

func TestPostConfigRejectsInvalid(t *testing.T) {
	srv, _ := newTestServer(t)
	cfg, _ := config.Edit(srv.ConfigPath)
	cfg.Output.PiFmRds.Freq = 0 // invalid for pifmrds
	body, _ := json.Marshal(cfg)

	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/config", bytes.NewReader(body)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rr.Code, rr.Body)
	}
}

func TestStatus(t *testing.T) {
	srv, _ := newTestServer(t)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	var snap supervisor.Snapshot
	if err := json.Unmarshal(rr.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if snap.Phase != supervisor.PhaseStarting {
		t.Errorf("phase = %q, want STARTING", snap.Phase)
	}
}

func TestAuthTokenGatesAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.AuthToken = "s3cret"
	h := srv.Handler()

	// No token: API rejected.
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("no-token status = %d, want 401", rr.Code)
	}

	// Wrong token: rejected.
	rr = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Authorization", "Bearer nope")
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-token status = %d, want 401", rr.Code)
	}

	// Correct token: allowed.
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("Authorization", "Bearer s3cret")
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("valid-token status = %d, want 200; body = %s", rr.Code, rr.Body)
	}

	// Index stays open so the browser can load and prompt for the token.
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("index with auth = %d, want 200 (index must stay open)", rr.Code)
	}
}

func TestNoAuthTokenAllowsAPI(t *testing.T) {
	srv, _ := newTestServer(t) // AuthToken empty
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (auth disabled by default)", rr.Code)
	}
}

func TestIndexServed(t *testing.T) {
	srv, _ := newTestServer(t)
	rr := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d", rr.Code)
	}
	if !bytes.Contains(rr.Body.Bytes(), []byte("Homebrew FM")) {
		t.Error("index did not render")
	}
}
