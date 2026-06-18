# Homebrew FM

A self-updating 24/7 FM radio station for a Raspberry Pi, built for passive
listening — digital minimalism, less screen time, and overseas content back on the
kitchen radio dial.

It pulls podcasts and news from RSS feeds, mixes them with local music, jingles and
oddities, and transmits FM — either **natively from the Pi's GPIO with RDS station
metadata** (via [PiFmRds](https://github.com/ChristopheJacquet/PiFmRds)) or over
**Bluetooth** to a BT-FM transmitter/speaker.

> A single static Go binary, `radiod`, with typed config, tests, an embedded web UI,
> and a supervised runtime. See [CLAUDE.md](CLAUDE.md) for the architecture.

## Features

- Native RSS podcast + news ingestion with retry + de-duplication
- Automatically regenerated playlist with a configurable block rotation
- Mix of music / podcasts / news / jingles / oddities
- Prioritises fresh content, spaces out repeats (`no_repeat_within`)
- Different retention rules for news / daily / weekly content
- **Dayparting**: time-of-day / day-of-week playlist windows (e.g. music only 00:00–06:00)
- **Weighted `RANDOM` blocks** for variety
- Two transmit backends:
  - **PiFmRds** — FM straight from GPIO4 with live **RDS now-playing** on the radio display
  - **Bluetooth** — `cvlc` → `bluealsa` to a BT speaker/transmitter
- **Browser config UI** — edit feeds/playlist/frequency, watch what's playing, and
  start/stop/restart from any device on your network; no SSH or file editing needed
- **One-line install** — `curl … | bash` on a fresh Pi, then configure in the browser
- Single static binary (UI embedded inside it), `systemd`-managed, graceful shutdown
- Samba-friendly content directories for easy management

## The web UI

Everything is configured from a single embedded browser UI (default
`http://<pi-hostname>.local:8080`) — no SSH or file editing needed. Edit feeds,
playlist, frequency and RDS name, watch what's playing, tail the logs, and
start/stop/restart from any device on your network. **Saving applies changes
automatically** (the radio restarts itself in a few seconds). More detail in
[`docs/web-ui.md`](docs/web-ui.md).

![Homebrew FM status and output panels](docs/webui-status.png)

<details>
<summary>Full configuration page</summary>

![Homebrew FM full configuration UI](docs/webui-full.png)

</details>

## Hardware

- Raspberry Pi (Zero 2 W or newer recommended; the ARMv6 build also runs on the original Zero W)
- For PiFmRds: a short wire antenna on GPIO4
- For Bluetooth: a cheap Bluetooth FM transmitter (or a BT speaker)
- Any FM radio

## Signal path

```text
RSS feeds → radiod (fetch + playlist) → sox → pi_fm_rds → GPIO4 (FM + RDS) → radio
                                      ↘ cvlc → bluealsa → Bluetooth FM transmitter → radio
```

## Quick start (recommended)

No programming needed. You only do two things: run one command on the Pi, then open
a web page.

**1. Prepare the Pi.** Flash Raspberry Pi OS with
[Raspberry Pi Imager](https://www.raspberrypi.com/software/) (64-bit recommended). In
the Imager settings (gear / `Ctrl+Shift+X`) set a hostname, enable **SSH**, and add
your **Wi-Fi** so it comes up headless. For the FM backend, hook a ~20 cm wire to
**GPIO4** (physical pin 7) as the antenna.

**2. Install.** SSH in (`ssh pi@<hostname>.local`) and run:

```bash
curl -fsSL https://raw.githubusercontent.com/fernandohermida/homebrew-fm/main/scripts/install.sh | bash
```

This downloads the right prebuilt binary for your Pi, installs the dependencies,
builds the `pi_fm_rds` helper, installs the `systemd` service, and starts it. (Add
`RADIOD_BT=1` before `bash` if you want the Bluetooth backend deps too.)

**3. Configure in your browser.** Open:

```text
http://<your-pi-hostname>.local:8080
```

From there you can set the station frequency and RDS name, add/remove feeds, tune the
playlist, see what's playing now, and restart the radio — all without touching a
config file. **Saving applies changes automatically** (the radio restarts itself in a
few seconds).

**4. Add your own audio.** Drop files (`.mp3 .m4a .flac .aac .ogg .opus .wav .webm`)
into the content folders in your home dir (over SFTP or Samba):

```text
~/radio/music/              # the music bed
~/radio/jingles/            # station idents
~/radio/eggs/               # easter-egg oddities (the EGG block)
~/radio/maintenance_music/  # what plays while feeds are being refreshed
```

`news/`, `dailyshow/` and `weeklyshow/` fill themselves from your feeds. You can drop
whole **album folders** into `music/` — subdirectories are scanned recursively and
tracks are picked at random.

**Or plug in a USB stick / SD card.** Set **External media dir** in the web UI (or
`[library] external_dir` in the config) to a mounted drive that contains `music/`,
`jingles/` and/or `eggs/` folders; those are **merged** with the built-in libraries, so
you can load music on any computer and just plug the drive into the Pi. New tracks are
picked up automatically on the next playlist cycle — no restart. See
[`docs/usb-music.md`](docs/usb-music.md) for the one-time mount setup. (A full-size
USB-A port makes this painless, so a **Pi 3B+/4/5** is the easy choice here.)

> The web UI has **no password** — it's meant for a trusted home network. It can edit
> config and stop/start the radio, so don't expose port 8080 to the internet.

## Building from source & development

You only need this if you're hacking on `radiod` itself. Go 1.24+ builds it; the Pi
never needs a Go toolchain (the binary is static).

```bash
make build        # local binary (./radiod) — for dry-runs on your machine
make check        # go vet + unit tests
make build-pi     # static ARMv6 binary (./radiod-pi)   — 32-bit OS / original Pi Zero W
make build-pi64   # static ARM64 binary (./radiod-pi64) — 64-bit OS (Pi Zero 2 W, Pi 3/4/5)
make deploy PI=pi@raspberrypi.local   # cross-compile + scp binary & example config to ~/radio
```

`make deploy` copies `radiod-pi` → `~/radio/radiod` and `config.example.toml` →
`~/radio/config.toml` (back up an edited config first). Tagged releases
(`git tag vX.Y.Z && git push --tags`) trigger `.github/workflows/release.yml`, which
builds both Pi binaries and attaches them to the GitHub Release — that's what the
one-line installer downloads.

The manual, fully-by-hand install (build `pi_fm_rds`, pair Bluetooth, write the
`systemd` unit yourself) is what [`scripts/install.sh`](scripts/install.sh) automates;
read it if you want to do those steps individually.

## Configuration

The web UI writes a single `config.toml` under `base_dir` (see
[`configs/config.example.toml`](configs/config.example.toml) for the full reference);
you can also edit it by hand and `sudo systemctl restart radiod`. It replaces the old
`serverlist`, `playlist_blocks`, and `MAX_*` constants:

- `[output]` — `backend = "pifmrds" | "bluetooth"`, frequency, RDS station name
- `[[feeds]]` — each feed's `url`, `category` (`news`/`dailyshow`/`weeklyshow`), `name`, `retain`
- `[playlist]` — the `blocks` rotation, `no_repeat_within`, and `[playlist.weights]`
- `[[schedule]]` — optional dayparting windows (`when = "00:00-06:00"`)
- `[retention]` — per-feed and backup caps
- `[webui]` — `enabled` and the listen `addr` (default `:8080`)

## Try it without hardware

```bash
./radiod --config configs/config.example.toml --dry-run
```

`--dry-run` builds one playlist against your `base_dir`, prints it with the RDS
metadata that would be transmitted, and exits without touching the radio.
`--once` runs a single play+maintenance cycle.

## Notes

- **Legal:** direct FM transmission from GPIO is unlicensed RF. Keep the antenna short,
  the power low, and stay within your local regulations.
- BBC feeds can be flaky; native fetch retries with backoff, and a per-feed `.downloaded`
  log prevents re-downloading episodes that retention has already played and removed.

## Have fun

A small Go service for getting the radio dial back into the kitchen. Chuck me a
Reddit DM if you end up using it.
