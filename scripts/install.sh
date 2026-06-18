#!/usr/bin/env bash
#
# Homebrew FM — one-line installer.
#
#   curl -fsSL https://raw.githubusercontent.com/fernandohermida/homebrew-fm/main/scripts/install.sh | bash
#
# Downloads the prebuilt radiod binary for this Pi from the latest GitHub
# Release, installs the runtime dependencies, builds the pi_fm_rds helper,
# installs the systemd service, and starts it. Everything else is configured in
# the browser at http://<this-pi>.local:8080
#
# Environment overrides:
#   RADIOD_REPO=owner/repo     (default: fernandohermida/homebrew-fm)
#   RADIOD_VERSION=vX.Y.Z       pin a release (default: latest)
#   RADIOD_SKIP_PIFM=1          skip building pi_fm_rds (Bluetooth-only setups)
#   RADIOD_BT=1                 also install the Bluetooth backend deps
#   RADIOD_USB_LABEL=LABEL      auto-mount a USB/SD drive with that filesystem
#                               label at $RADIOD_USB_MOUNT and use it for extra
#                               music/jingles/eggs (see docs/usb-music.md)
#   RADIOD_USB_MOUNT=/mnt/radio mount point for the above (default /mnt/radio)
set -euo pipefail

REPO="${RADIOD_REPO:-fernandohermida/homebrew-fm}"
RUN_USER="${SUDO_USER:-$(id -un)}"
HOME_DIR="$(getent passwd "$RUN_USER" | cut -d: -f6)"
BASE_DIR="$HOME_DIR/radio"
SERVICE="/etc/systemd/system/radiod.service"

say() { printf '\033[1;36m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31mError:\033[0m %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = "Linux" ] || die "this installer is for the Raspberry Pi (Linux)"

# 1. Pick the right prebuilt binary for this CPU.
case "$(uname -m)" in
  aarch64|arm64) ASSET="radiod-pi64" ;;   # 64-bit Raspberry Pi OS (Zero 2 W, Pi 3/4/5)
  armv6l|armv7l) ASSET="radiod-pi"   ;;   # 32-bit OS / original Pi Zero W
  *) die "unsupported architecture: $(uname -m)" ;;
esac

# 2. Resolve the release tag.
if [ -n "${RADIOD_VERSION:-}" ]; then
  TAG="$RADIOD_VERSION"
else
  say "Finding the latest release of $REPO…"
  TAG="$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" \
    | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  [ -n "$TAG" ] || die "could not determine latest release; set RADIOD_VERSION=vX.Y.Z"
fi
say "Installing radiod $TAG ($ASSET) for user '$RUN_USER' into $BASE_DIR"

# 3. Runtime dependencies (the binary itself needs none; the backends shell out).
say "Installing dependencies (sudo)…"
sudo apt-get update -qq
sudo apt-get install -y sox libsox-fmt-all curl ca-certificates >/dev/null
if [ "${RADIOD_SKIP_PIFM:-0}" != "1" ]; then
  sudo apt-get install -y git build-essential >/dev/null
fi
if [ "${RADIOD_BT:-0}" = "1" ]; then
  sudo apt-get install -y vlc bluez-alsa-utils alsa-utils >/dev/null
fi

# 4. Download the binary.
mkdir -p "$BASE_DIR"
say "Downloading binary…"
curl -fsSL "https://github.com/$REPO/releases/download/$TAG/$ASSET" -o "$BASE_DIR/radiod"
chmod +x "$BASE_DIR/radiod"

# 5. Build pi_fm_rds (native FM helper) unless skipped.
if [ "${RADIOD_SKIP_PIFM:-0}" != "1" ] && ! command -v pi_fm_rds >/dev/null 2>&1; then
  say "Building pi_fm_rds…"
  tmp="$(mktemp -d)"
  git clone --depth=1 https://github.com/ChristopheJacquet/PiFmRds.git "$tmp" >/dev/null 2>&1
  make -C "$tmp/src" >/dev/null
  sudo cp "$tmp/src/pi_fm_rds" /usr/local/bin/
  rm -rf "$tmp"
fi

# 6. Seed the config (never overwrite an existing one).
if [ ! -f "$BASE_DIR/config.toml" ]; then
  say "Writing default config…"
  curl -fsSL "https://raw.githubusercontent.com/$REPO/$TAG/configs/config.example.toml" -o "$BASE_DIR/config.toml"
  # Point base_dir at this user's radio dir (absolute, since the service runs as root).
  sed -i "s|^base_dir.*|base_dir = \"$BASE_DIR\"|" "$BASE_DIR/config.toml"
fi
chown -R "$RUN_USER":"$RUN_USER" "$BASE_DIR"

# 6b. Optional: auto-mount a USB/SD drive (by label) for extra music. Opt-in via
#     RADIO_USB_LABEL; the default install does nothing here.
if [ -n "${RADIOD_USB_LABEL:-}" ]; then
  USB_MOUNT="${RADIOD_USB_MOUNT:-/mnt/radio}"
  say "Setting up USB/SD auto-mount: LABEL=$RADIOD_USB_LABEL -> $USB_MOUNT"
  sudo mkdir -p "$USB_MOUNT"
  uid="$(id -u "$RUN_USER")"; gid="$(id -g "$RUN_USER")"
  fstab_line="LABEL=$RADIOD_USB_LABEL  $USB_MOUNT  auto  defaults,nofail,x-systemd.automount,uid=$uid,gid=$gid  0  0"
  if ! grep -qsF "$USB_MOUNT" /etc/fstab; then
    echo "$fstab_line" | sudo tee -a /etc/fstab >/dev/null
    sudo systemctl daemon-reload
    sudo mount -a || say "drive not present yet — it will mount when plugged in"
  fi
  # Point external_dir at the mount so radiod scans <mount>/{music,jingles,eggs}.
  sed -i "s|^external_dir.*|external_dir = \"$USB_MOUNT\"|" "$BASE_DIR/config.toml"
fi

# 7. Install + start the service. Runs as root so the default GPIO/FM backend,
#    Bluetooth, and the web UI all work without further setup.
say "Installing systemd service…"
sudo tee "$SERVICE" >/dev/null <<EOF
[Unit]
Description=Homebrew FM (radiod)
After=bluetooth.target sound.target network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=$BASE_DIR
ExecStart=$BASE_DIR/radiod --config $BASE_DIR/config.toml
Restart=always
RestartSec=10
KillSignal=SIGTERM
TimeoutStopSec=30

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable --now radiod.service

HOST="$(hostname)"
cat <<EOF

$(say "Done.")
  radiod is running. Configure it in your browser:

      http://$HOST.local:8080
      (or http://<this-pi-ip>:8080)

  Drop music/jingles into:  $BASE_DIR/{music,jingles,eggs,maintenance_music}
  Or plug in a USB/SD drive: set "External media dir" in the web UI (docs/usb-music.md)
  Logs:                     journalctl -u radiod -f
EOF
