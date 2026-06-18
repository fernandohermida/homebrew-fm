# Plug-in USB / SD music

Homebrew FM can play music (and jingles / eggs) from a removable drive in addition to
the built-in `~/radio` libraries. Load a USB stick or SD card on any computer, plug it
into the Pi, and its tracks are merged into rotation — no SSH, no restart.

## How it works

Set **External media dir** in the web UI (Advanced panel) — or `[library] external_dir`
in `config.toml` — to the path where the drive is mounted, e.g. `/mnt/radio`. The radio
then scans these subfolders of that path **in addition to** the matching folders under
`base_dir`:

```
<external_dir>/music/      ->  merged with ~/radio/music
<external_dir>/jingles/    ->  merged with ~/radio/jingles
<external_dir>/eggs/       ->  merged with ~/radio/eggs
```

- **Album folders are fine.** Subdirectories are scanned recursively, so
  `music/Artist - Album/01 Track.mp3` works; every track is flattened into one pool and
  picked at random. (Selection is per-track, so a 20-track album is more likely to be
  drawn than a lone single.)
- **Merged, not replaced.** Built-in `~/radio` content keeps playing; the drive adds to
  it. If no drive is mounted, the missing path is silently skipped.
- **Auto-detected each cycle.** The playlist is rebuilt every PLAY cycle, so newly added
  files appear within minutes without a restart.
- Supported extensions: `.mp3 .m4a .flac .aac .ogg .opus .wav .webm`.

## Lay out the drive

On your computer, format the drive (FAT32/exFAT is fine and cross-platform) and create
the folders you want at its root:

```
RADIO (drive)
├── music/
│   ├── Tycho - Dive/
│   │   ├── 01 A Walk.mp3
│   │   └── 02 Hours.mp3
│   └── some-single.mp3
├── jingles/        (optional)
└── eggs/           (optional)
```

## Mount it on the Pi (one-time)

Raspberry Pi OS **Lite** (the usual headless setup) does not auto-mount USB drives, so
mount the drive at a stable path once. The robust way is to mount **by filesystem label**
so it works regardless of which USB port or device order it gets.

1. Give the drive's partition a label (e.g. `RADIO`) when you format it, or set it later.
2. Find the label / device:

   ```bash
   lsblk -f
   ```

3. Create a mount point and add an `/etc/fstab` entry. `nofail` keeps the Pi booting when
   no drive is plugged in; `x-systemd.automount` mounts it on first access:

   ```bash
   sudo mkdir -p /mnt/radio
   echo 'LABEL=RADIO  /mnt/radio  auto  defaults,nofail,x-systemd.automount,uid=1000,gid=1000  0  0' | sudo tee -a /etc/fstab
   sudo systemctl daemon-reload
   sudo mount -a
   ```

   (`uid=1000,gid=1000` is the default `pi` user for FAT/exFAT, which don't carry Unix
   ownership. Adjust if your user differs.)

4. In the web UI → **Advanced**, set **External media dir** to `/mnt/radio` and **Save**.

That's it — copy music onto the drive from any computer, plug it into the Pi, and the new
tracks join the rotation on the next cycle.

## Hardware note

A **Pi 3B+/4/5** has full-size USB-A ports, so a stick plugs straight in — the easiest
option for swapping music. A Pi Zero 2 W only has a micro-USB OTG data port, so it needs
a micro-USB-OTG-to-USB-A adapter. The Pi's own microSD card stays the OS/boot disk; the
swappable music lives on the USB drive. (A "second SD card" only works through a USB SD
reader, which is electrically just a USB stick.)
