// Command radiod is the Homebrew FM daemon: it builds and transmits a looping
// playlist of podcasts, news, music and jingles, refreshing content in the
// background.
package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"log/slog"

	"github.com/fernandohermida/homebrew-fm/internal/config"
	"github.com/fernandohermida/homebrew-fm/internal/feeds"
	"github.com/fernandohermida/homebrew-fm/internal/fetch"
	"github.com/fernandohermida/homebrew-fm/internal/library"
	"github.com/fernandohermida/homebrew-fm/internal/nowplaying"
	"github.com/fernandohermida/homebrew-fm/internal/output"
	"github.com/fernandohermida/homebrew-fm/internal/playlist"
	"github.com/fernandohermida/homebrew-fm/internal/retention"
	"github.com/fernandohermida/homebrew-fm/internal/schedule"
	"github.com/fernandohermida/homebrew-fm/internal/supervisor"
	"github.com/fernandohermida/homebrew-fm/internal/webui"
)

func main() {
	cfgPath := flag.String("config", "config.toml", "path to the TOML config file")
	dryRun := flag.Bool("dry-run", false, "build one playlist, print it (with RDS metadata), and exit without transmitting")
	once := flag.Bool("once", false, "run a single PLAY+MAINTAIN cycle, then exit")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(*cfgPath, *dryRun, *once, logger); err != nil {
		logger.Error("radiod exited with error", "err", err)
		os.Exit(1)
	}
}

func run(cfgPath string, dryRun, once bool, logger *slog.Logger) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	lib := library.New(cfg.BaseDir)
	lib.External = cfg.Library.ExternalDir
	if err := lib.EnsureLayout(); err != nil {
		return err
	}
	logger.Info("config loaded", "base_dir", cfg.BaseDir, "external_dir", cfg.Library.ExternalDir, "backend", cfg.Output.Backend, "feeds", len(cfg.Feeds))

	sched, err := schedule.Compile(cfg)
	if err != nil {
		return err
	}
	builder := playlist.New(lib, cfg, logger)
	builder.Schedule = sched

	if dryRun {
		return dryRunPlaylist(builder, lib, cfg, logger)
	}

	backend, err := output.New(cfg, logger)
	if err != nil {
		return err
	}
	defer backend.Close()

	status := supervisor.NewStatus()
	sup := &supervisor.Supervisor{
		Cfg:        cfg,
		Lib:        lib,
		Backend:    backend,
		Parser:     feeds.NewParser(&http.Client{Timeout: 60 * time.Second}),
		Downloader: fetch.NewDownloader(logger),
		Builder:    builder,
		Retainer:   retention.New(lib, cfg, logger),
		Logger:     logger,
		Rand:       rand.New(rand.NewSource(time.Now().UnixNano())),
		Status:     status,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if once {
		sup.RunOnce(ctx)
		return nil
	}

	// Web UI: a saved config or a Restart click cancels ctx (same path as
	// SIGTERM); the process exits cleanly and systemd's Restart=always brings it
	// back up with the new config.
	if cfg.WebUI.Enabled {
		srv := &webui.Server{
			Addr:       cfg.WebUI.Addr,
			ConfigPath: cfgPath,
			Service:    "radiod",
			Status:     status,
			Logger:     logger,
			Restart:    stop,
			AuthToken:  cfg.WebUI.AuthToken,
		}
		go func() {
			if err := srv.ListenAndServe(ctx); err != nil {
				logger.Error("web ui server error", "err", err)
			}
		}()
	}

	logger.Info("radiod starting")
	if err := sup.Run(ctx); err != nil && ctx.Err() == nil {
		return err
	}
	logger.Info("radiod stopped")
	return nil
}

// dryRunPlaylist builds a playlist and prints it with the metadata that would
// be transmitted, without touching the radio hardware.
func dryRunPlaylist(builder *playlist.Builder, lib *library.Library, cfg *config.Config, logger *slog.Logger) error {
	paths, err := builder.Build()
	if err != nil {
		return err
	}
	logger.Info("dry run: playlist built", "tracks", len(paths), "file", lib.PlaylistPath())
	for i, p := range paths {
		meta := nowplaying.For(p, lib, cfg.Output.PiFmRds.PS)
		fmt.Printf("%2d. %-50s  [PS=%q RT=%q]\n", i+1, p, meta.PS, meta.Text)
	}
	if len(paths) == 0 {
		fmt.Println("(empty playlist — no media files found under base_dir)")
	}
	return nil
}
