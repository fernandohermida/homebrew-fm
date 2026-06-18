// Package webui serves a small, dependency-free browser UI for configuring and
// monitoring radiod on the local network. The entire front-end (a single HTML
// page with inline CSS/JS) is embedded into the binary, so it ships inside the
// same static executable and needs no build step or runtime.
//
// It has no authentication and is intended for a trusted home LAN only: it can
// rewrite the config and stop/start the service.
package webui

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/supervisor"
)

//go:embed assets/index.html
var indexHTML []byte

// Server is the web UI. Restart is called to apply a saved config: it should
// trigger the same clean shutdown as SIGTERM (cancel the root context); systemd
// then restarts radiod with the new config.
type Server struct {
	Addr       string
	ConfigPath string
	Service    string // systemd unit name, e.g. "radiod"
	Status     *supervisor.Status
	Logger     *slog.Logger
	Restart    func()
	// AuthToken, when non-empty, requires an "Authorization: Bearer <token>"
	// header on every request except GET /. Empty disables auth (the default).
	AuthToken string
}

// Handler builds the HTTP routes. Exposed separately from ListenAndServe so it
// can be exercised with net/http/httptest.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", s.handleIndex)
	mux.HandleFunc("GET /api/config", s.handleGetConfig)
	mux.HandleFunc("POST /api/config", s.handlePostConfig)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("POST /api/service/{action}", s.handleService)
	mux.HandleFunc("GET /api/logs", s.handleLogs)
	return s.withAuth(mux)
}

// withAuth gates every route except GET / behind a bearer token when AuthToken
// is set. The index page stays open so the browser can load and prompt for the
// token; all data/control endpoints require it. When AuthToken is empty the
// wrapper is a pass-through (no behaviour change for trusted-LAN installs).
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.AuthToken == "" || (r.Method == http.MethodGet && r.URL.Path == "/") {
			next.ServeHTTP(w, r)
			return
		}
		const prefix = "Bearer "
		got := r.Header.Get("Authorization")
		if !strings.HasPrefix(got, prefix) ||
			subtle.ConstantTimeCompare([]byte(got[len(prefix):]), []byte(s.AuthToken)) != 1 {
			s.writeError(w, http.StatusUnauthorized, errors.New("missing or invalid auth token"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ListenAndServe serves until ctx is cancelled, then shuts down gracefully.
func (s *Server) ListenAndServe(ctx context.Context) error {
	srv := &http.Server{
		Addr:              s.Addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	s.Logger.Info("web ui listening", "addr", s.Addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(indexHTML)
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := config.Edit(s.ConfigPath)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handlePostConfig(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // cap config payload at 1 MiB
	var cfg config.Config
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		s.writeError(w, http.StatusBadRequest, fmt.Errorf("invalid JSON: %w", err))
		return
	}
	cfg.ApplyDefaults()
	if err := config.Save(s.ConfigPath, &cfg); err != nil {
		// Validation failures land here; surface them to the form unchanged.
		s.writeError(w, http.StatusBadRequest, err)
		return
	}
	s.Logger.Info("config saved via web ui; restarting to apply")
	s.writeJSON(w, http.StatusOK, map[string]string{"message": "Saved. Restarting to apply…"})
	s.restartSoon()
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, http.StatusOK, s.Status.Snapshot())
}

func (s *Server) handleService(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	switch action {
	case "restart":
		// Reuse the clean in-process shutdown; systemd brings us back up. This
		// needs no elevated privilege, unlike stop/start below.
		s.writeJSON(w, http.StatusOK, map[string]string{"message": "Restarting…"})
		s.restartSoon()
	case "stop", "start":
		out, err := s.systemctl(action)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, fmt.Errorf("%s failed: %s: %w", action, out, err))
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"message": action + " ok"})
	default:
		s.writeError(w, http.StatusBadRequest, fmt.Errorf("unknown action %q", action))
	}
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "journalctl", "-u", s.Service, "-n", "200", "--no-pager", "-o", "short-iso").CombinedOutput()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if err != nil {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "could not read journal for %q: %v\n%s", s.Service, err, out)
		return
	}
	_, _ = w.Write(out)
}

// restartSoon triggers the clean shutdown after a short delay so the HTTP
// response is flushed to the browser first.
func (s *Server) restartSoon() {
	if s.Restart == nil {
		return
	}
	go func() {
		time.Sleep(500 * time.Millisecond)
		s.Restart()
	}()
}

// systemctl runs `sudo -n systemctl <action> <service>`. This works out of the
// box when radiod runs as root (the installer's default); a non-root install
// needs a passwordless sudoers rule for these actions on the radiod unit.
func (s *Server) systemctl(action string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sudo", "-n", "systemctl", action, s.Service).CombinedOutput()
	return string(out), err
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.Logger.Warn("web ui: encode response", "err", err)
	}
}

func (s *Server) writeError(w http.ResponseWriter, code int, err error) {
	s.writeJSON(w, code, map[string]string{"error": err.Error()})
}
