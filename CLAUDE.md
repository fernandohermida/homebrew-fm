# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

**Homebrew FM** — a self-updating 24/7 FM radio station for a Raspberry Pi. It
downloads podcasts/news from RSS feeds, mixes them with local music/jingles into a
looping playlist, and transmits FM — either natively from the Pi GPIO with RDS
metadata (via the external `pi_fm_rds` helper) or over Bluetooth (`cvlc` →
`bluealsa`).

It is a **single compiled Go binary** (`radiod`) with an embedded browser UI for
configuration and status (`internal/webui`, served on the LAN, default `:8080`).

## Commands

```bash
make build      # ./radiod (local)
make test       # go test ./...
make check      # go vet ./... + tests
make build-pi   # static ARMv6 binary ./radiod-pi   (CGO disabled, GOARM=6) — runs on any Pi
make build-pi64 # static ARM64 binary ./radiod-pi64 — 64-bit Raspberry Pi OS
make deploy PI=pi@host   # scp binary + example config to ~/radio on the Pi

go test ./internal/playlist/ -run TestNoRepeat   # a single test
```

There is no Go toolchain on the Pi — always cross-compile with `make build-pi`. The
binary is static (no libc), so the only Pi-side dependencies are the external tools
it shells out to (`sox`/`pi_fm_rds` for the PiFmRds backend; `cvlc`/`bluealsa` for
Bluetooth).

## Repo vs. runtime layout (important)

The code does **not** run from this repo. On the Pi everything lives under
`base_dir` (default `~/radio`): the `radiod` binary, `config.toml`, and the content
directories (`dailyshow/`, `weeklyshow/`, `news/`, `music/`, `jingles/`, `eggs/`,
`maintenance_music/`, `backupdaily/`, `backupweekly/`, `playlists/`, `logs/`). These
content dirs exist only on the Pi; `radiod` creates them on startup
(`library.EnsureLayout`). Editing files in this repo changes nothing until the binary
is rebuilt and redeployed.

## Architecture (the big picture)

`cmd/radiod/main.go` loads config, builds the dependency graph, and runs the
**supervisor**, a `PLAY ⇄ MAINTAIN` state machine (`internal/supervisor`):

- **PLAY** — `playlist.Build()` writes `playlists/loop.m3u`, then each track is
  transmitted via the configured `output.Backend`, with `nowplaying` metadata.
- **MAINTAIN** — feeds are fetched/downloaded (covered by maintenance music playing
  one track at a time), then `retention.Apply()` runs against the just-played
  playlist. Then it loops back.

Alongside the loop, the **web UI** (`internal/webui`) serves config/status over HTTP.
Saving config or hitting Restart cancels the same `context.Context` as SIGTERM; the
process exits cleanly and `systemd` `Restart=always` brings it back with the new
config. (That restart is the only thing the `Restart=always` line is really for; the
PLAY⇄MAINTAIN loop is internal.) SIGTERM/SIGINT unwind the current track cleanly.

### Package map

| Package | Responsibility |
|---|---|
| `internal/config` | Typed TOML load + validation + `Save`; defines the `Category`/`Block` enums everyone shares |
| `internal/library` | `base_dir` layout, category→dir contract, audio detection, timestamp naming |
| `internal/feeds` | RSS/Atom parse → `[]Episode` (via `gofeed`) |
| `internal/fetch` | Atomic downloads, retry/backoff, per-feed `.downloaded` de-dup log |
| `internal/playlist` | Block expansion, SHOW freshness/backup fallback, `no_repeat_within`, `RANDOM` weighted blocks |
| `internal/schedule` | Dayparting: parse `when` windows, pick active blocks |
| `internal/retention` | Played-file disposition + cap trimming + per-feed retain |
| `internal/bluetooth` | Trusted+connected+bluealsa sink probe |
| `internal/output` | `Backend` interface + `pifmrds` and `bluetooth` implementations |
| `internal/nowplaying` | Media path → RDS PS/RT strings |
| `internal/supervisor` | The PLAY⇄MAINTAIN loop + the thread-safe `Status` the web UI reads |
| `internal/webui` | Embedded browser UI: edit config, view status/now-playing, restart/stop/start |

### Key cross-cutting contracts

- **Categories** (`news`/`dailyshow`/`weeklyshow`) are defined once in
  `config.Category` and mapped to directories in `library.CategoryDir`. Adding a
  content category is a config + `library` change, not a four-file edit like before.
- **Blocks** are `config.Block` (`JINGLE/NEWS/MUSIC/SHOW/EGG/RANDOM`). `RANDOM` is a
  meta-block resolved by `playlist.weightedBlock` using `[playlist.weights]`; it is
  the only place weights are consulted.
- **Retention dispositions** (in `retention.disposePlayed`): played daily → delete,
  played weekly → move to `backupweekly/`, played backups → `touch` (rotate to back of
  the freshness queue). These rules are deliberate; check the package tests before
  changing them.
- **De-dup**: `fetch` records every downloaded episode's key in `<feedDir>/.downloaded`
  so an episode deleted by retention is not re-downloaded. That file is not audio, so
  retention never trims it.

### Output backends

`output.Backend.Play(ctx, path, meta)` blocks until a track ends or `ctx` is
cancelled. Two impls:
- `bluetooth.go` — waits for a sink (`internal/bluetooth`) then runs `cvlc` to play
  the track into the `bluealsa` device.
- `pifmrds.go` — keeps **one** `pi_fm_rds` process alive (so the FM carrier never
  drops between tracks), pipes each track decoded by `sox` into its stdin, and pushes
  RDS PS/RT through its `-ctl` FIFO. This path needs root/DMA and real hardware; it
  cannot be exercised on a dev machine, so verify it on the Pi.

## Testing & verification

- `go test ./...` covers config validation, RSS parsing (`internal/feeds/testdata/`),
  fetch/dedup (httptest), playlist building + weighting, schedule windows, retention
  dispositions, and nowplaying truncation — all against `t.TempDir()` fixtures.
- `radiod --dry-run --config <cfg>` builds a playlist and prints it with RDS metadata
  without transmitting — the fastest way to sanity-check selection logic. Note the
  config's `base_dir` must be a path the binary resolves the same way you do (on
  Windows dev machines, avoid MSYS `/tmp` paths; use a real or relative path).
- `radiod --once` runs a single PLAY+MAINTAIN cycle.

## Conventions

- Paths are always built through `library.Library` (`l.Path(...)`, `l.FeedDir(...)`),
  never hard-coded dir names. Audio detection goes through `library.IsAudio`.
- Pure logic (selection, parsing, disposition) takes injected `*rand.Rand` / clock /
  command runners so it stays unit-testable; only the thin process-spawning layers
  (`output`, `bluetooth`) touch real binaries.
- Module path: `github.com/fernandohermida/homebrew-fm`.
