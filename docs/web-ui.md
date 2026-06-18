# The Homebrew FM web UI

`radiod` serves a small, single-page configuration and status UI directly from the
binary (the markup lives in [`internal/webui/assets/index.html`](../internal/webui/assets/index.html)
and is embedded at build time). It listens on `[webui].addr` — default `:8080` — and
is meant for a **trusted home network**: by default there is no password, and it can
edit config and stop/start the radio, so don't expose port 8080 to the internet.

Open it at:

```text
http://<your-pi-hostname>.local:8080
```

## Hardening on an untrusted network

The UI can rewrite the config and stop/start the service, so if the LAN isn't fully
trusted, lock it down one of two ways:

- **Bind to loopback only** — set `addr = "127.0.0.1:8080"`. The UI is then reachable
  only from the Pi itself; use an SSH tunnel (`ssh -L 8080:localhost:8080 pi@host`) to
  open it in your browser.
- **Require a token** — set `[webui].auth_token` to a long random string. Every request
  except the page load then needs an `Authorization: Bearer <token>` header; the page
  prompts for the token once and remembers it for the browser session. Leave it empty
  to keep the open, no-password behaviour.

The config file may contain feed URLs with embedded API keys, so `radiod` writes it
with `0600` permissions (owner-only).

## Status & output at a glance

The top of the page shows live status (current phase, now-playing track, RDS text,
playlist length, last error) and the transmit output settings.

![Status and output panels](webui-status.png)

## Full configuration page

Below the status panel, the rest of the page is the editable config — feeds, playlist
block rotation, optional dayparting schedule, retention caps, and advanced
options — followed by a live log tail. **Save & apply** writes `config.toml` and
restarts the radio (~a few seconds) so changes take effect.

![Full configuration UI](webui-full.png)

## Sections

| Section | What it controls |
|---|---|
| **Status** | Live phase (`PLAY` / `MAINTAIN` / `STARTING`), now-playing path, RDS text, playlist length, last error; plus Restart / Stop / Start / Refresh-logs buttons |
| **Output** | Backend (`pifmrds` / `bluetooth`), FM frequency, RDS station name (max 8 chars), `pi_fm_rds` binary path, Bluetooth wait interval |
| **Feeds** | One row per RSS feed: URL, category (`news` / `dailyshow` / `weeklyshow`), display name, and `retain` (0 = keep all, else newest N) |
| **Playlist** | Block rotation (`JINGLE NEWS MUSIC SHOW EGG RANDOM`), `no_repeat_within`, and `RANDOM` weights |
| **Schedule** | Optional dayparting windows, e.g. `00:00-06:00` → a block list for that time |
| **Retention** | Per-feed and backup caps (daily / weekly / backup daily / backup weekly) |
| **Advanced** | Base directory, external media dir (USB/SD mount whose `music/`/`jingles/`/`eggs/` folders merge with the built-in libraries — see [`usb-music.md`](usb-music.md)), web UI listen address, and web UI enable toggle |
| **Logs** | Tail of the runtime log |

## Regenerating these screenshots

The images are rendered from a static, sample-data copy of the real UI markup, so they
stay faithful to the shipped interface without needing a running Pi:

```bash
# from docs/, with headless Chrome or Edge available
chrome --headless --disable-gpu --hide-scrollbars --force-device-scale-factor=2 \
  --window-size=960,1700 --screenshot=webui-full.png   "file://$PWD/screenshot-src.html"
chrome --headless --disable-gpu --hide-scrollbars --force-device-scale-factor=2 \
  --window-size=960,640  --screenshot=webui-status.png "file://$PWD/screenshot-top-src.html"
```

`screenshot-src.html` mirrors `internal/webui/assets/index.html` with realistic sample
values baked in; `screenshot-top-src.html` is the trimmed status-and-output view. If
the real UI markup changes, update the screenshot sources to match and re-render.
