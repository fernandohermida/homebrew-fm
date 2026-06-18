// Package config defines the typed configuration for radiod and loads it from
// a single TOML file, giving one validated source of truth for feeds, the
// playlist, the output backend, and retention caps.
package config

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Category is a feed category. These three values are a contract shared with
// the on-disk runtime layout (see internal/library): each maps to a top-level
// directory under base_dir.
type Category string

const (
	CategoryNews       Category = "news"
	CategoryDailyShow  Category = "dailyshow"
	CategoryWeeklyShow Category = "weeklyshow"
)

func (c Category) valid() bool {
	switch c {
	case CategoryNews, CategoryDailyShow, CategoryWeeklyShow:
		return true
	}
	return false
}

// Block is a playlist building block. The playlist is an ordered sequence of
// these tokens; each expands to exactly one media file when a playlist is
// built (see internal/playlist).
type Block string

const (
	BlockJingle Block = "JINGLE"
	BlockNews   Block = "NEWS"
	BlockMusic  Block = "MUSIC"
	BlockShow   Block = "SHOW"
	BlockEgg    Block = "EGG"
	// BlockRandom fills a slot by weighted-random choice among the content
	// blocks (see [playlist.weights]). It is not itself a content source.
	BlockRandom Block = "RANDOM"
)

// ContentBlocks are the blocks that map directly to a media source.
var ContentBlocks = []Block{BlockJingle, BlockNews, BlockMusic, BlockShow, BlockEgg}

func (b Block) valid() bool {
	switch b {
	case BlockJingle, BlockNews, BlockMusic, BlockShow, BlockEgg, BlockRandom:
		return true
	}
	return false
}

// IsContent reports whether the block maps to a media source (i.e. not RANDOM).
func (b Block) IsContent() bool { return b != BlockRandom && b.valid() }

// Backend selects the transmit path.
const (
	BackendPiFmRds   = "pifmrds"
	BackendBluetooth = "bluetooth"
)

// Duration wraps time.Duration so it can be decoded from a TOML string such as
// "10s". BurntSushi/toml calls UnmarshalText for types implementing it.
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// MarshalText renders the duration back to a TOML string (e.g. "10s") so a
// config loaded with Load round-trips cleanly through Save.
func (d Duration) MarshalText() ([]byte, error) {
	return []byte(d.Duration.String()), nil
}

// Config is the fully parsed, validated configuration.
type Config struct {
	BaseDir   string           `toml:"base_dir"`
	Output    Output           `toml:"output"`
	Feeds     []Feed           `toml:"feeds"`
	Playlist  Playlist         `toml:"playlist"`
	Schedule  []ScheduleWindow `toml:"schedule"`
	Retention Retention        `toml:"retention"`
	WebUI     WebUI            `toml:"webui"`
	Library   Library          `toml:"library"`

	// rawBaseDir is BaseDir exactly as written in the file (before ~ expansion),
	// so Save can write it back unchanged instead of the resolved absolute path.
	rawBaseDir string `toml:"-"`
	// rawExternalDir is Library.ExternalDir as written (before ~ expansion), so Save
	// round-trips it unchanged like rawBaseDir.
	rawExternalDir string `toml:"-"`
}

// Library configures content sources beyond base_dir. ExternalDir, when set,
// points at a removable-media mount (USB stick / SD card) whose music/, jingles/
// and eggs/ subdirectories are scanned and merged with the matching base_dir
// libraries. It is optional and may be absent at runtime (no media plugged in),
// in which case it is silently skipped.
type Library struct {
	ExternalDir string `toml:"external_dir"`
}

// WebUI configures the embedded browser configuration/status server. It binds
// on the LAN; set AuthToken (or bind to loopback) when the network is not
// trusted, otherwise anyone on the LAN can rewrite the config and stop/start the
// service.
type WebUI struct {
	Enabled   bool   `toml:"enabled"`    // default true
	Addr      string `toml:"addr"`       // listen address, default ":8080"
	AuthToken string `toml:"auth_token"` // optional bearer token; empty disables auth
}

// Output configures the transmit backend.
type Output struct {
	Backend   string          `toml:"backend"`
	PiFmRds   PiFmRdsOutput   `toml:"pifmrds"`
	Bluetooth BluetoothOutput `toml:"bluetooth"`
}

// PiFmRdsOutput configures native FM + RDS transmission via the pi_fm_rds
// helper (see https://github.com/ChristopheJacquet/PiFmRds).
type PiFmRdsOutput struct {
	Freq   float64 `toml:"freq"`   // MHz, e.g. 103.0
	PS     string  `toml:"ps"`     // RDS Program Service / station name, <=8 chars
	Binary string  `toml:"binary"` // path to the pi_fm_rds executable
}

// BluetoothOutput configures the fallback cvlc -> bluealsa path.
type BluetoothOutput struct {
	WaitInterval Duration `toml:"wait_interval"` // poll interval while waiting for a sink
}

// Feed is one RSS/Atom source. Name doubles as the on-disk subdirectory name
// under the category directory, so it must be filesystem-safe.
type Feed struct {
	URL      string   `toml:"url"`
	Category Category `toml:"category"`
	Name     string   `toml:"name"`
	Retain   int      `toml:"retain"` // 0 = keep all; otherwise keep newest N episodes
}

// Playlist describes the default block rotation and selection tuning.
type Playlist struct {
	Blocks         []Block       `toml:"blocks"`
	NoRepeatWithin int           `toml:"no_repeat_within"` // 0 = disabled
	Weights        map[Block]int `toml:"weights"`          // missing = weight 1
}

// ScheduleWindow is one dayparting rule. When is a human window such as
// "00:00-06:00" or "mon 07:00"; it is parsed by internal/schedule. The first
// window whose When matches the current time wins; otherwise Playlist.Blocks
// is used.
type ScheduleWindow struct {
	When   string  `toml:"when"`
	Blocks []Block `toml:"blocks"`
}

// Retention holds the per-feed and backup trimming caps.
type Retention struct {
	MaxDailyPerFeed  int `toml:"max_daily_per_feed"`
	MaxWeeklyPerFeed int `toml:"max_weekly_per_feed"`
	MaxBackupDaily   int `toml:"max_backup_daily"`
	MaxBackupWeekly  int `toml:"max_backup_weekly"`
}

// Load reads, decodes, applies defaults to, validates, and returns the config
// at path, with ~ in base_dir expanded to an absolute path. Any problem returns
// a descriptive error so the daemon fails fast.
func Load(path string) (*Config, error) {
	cfg, err := decode(path)
	if err != nil {
		return nil, err
	}
	if err := cfg.expandPaths(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

// Edit loads the config for the web UI: like Load but base_dir is left in its
// original unexpanded form (e.g. "~/radio") so it round-trips through the form
// and Save unchanged.
func Edit(path string) (*Config, error) {
	cfg, err := decode(path)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

// decode reads and decodes the TOML file and applies defaults, without
// expanding paths or validating. rawBaseDir is recorded for Save.
func decode(path string) (*Config, error) {
	var cfg Config
	md, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return nil, fmt.Errorf("unknown keys in %s: %v", path, undecoded)
	}

	// webui.enabled defaults to true; a plain bool can't tell "omitted" from
	// "false", so consult the decoded metadata before applying the default.
	if !md.IsDefined("webui", "enabled") {
		cfg.WebUI.Enabled = true
	}

	cfg.applyDefaults()
	cfg.rawBaseDir = cfg.BaseDir                 // unexpanded, defaulted value for Save
	cfg.rawExternalDir = cfg.Library.ExternalDir // unexpanded value for Save
	return &cfg, nil
}

// Save validates c, then atomically writes it back to path as TOML (temp file +
// rename, so a crash mid-write never leaves a truncated config). base_dir is
// written in its original unexpanded form (e.g. "~/radio") when known, so a
// round-trip through Load/Save does not rewrite it to an absolute path.
func Save(path string, c *Config) error {
	if err := c.Validate(); err != nil {
		return fmt.Errorf("refusing to save invalid config: %w", err)
	}

	enc := *c // shallow copy; we only swap path fields for encoding
	if c.rawBaseDir != "" {
		enc.BaseDir = c.rawBaseDir
	}
	if c.rawExternalDir != "" {
		enc.Library.ExternalDir = c.rawExternalDir
	}

	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(&enc); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}

	// 0o600: the config may hold feed URLs with embedded API keys, so keep it
	// readable only by the owner.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// ApplyDefaults fills in default values for any unset fields. It is exported
// for callers (e.g. the web UI) that build a Config from scratch rather than
// via Load.
func (c *Config) ApplyDefaults() { c.applyDefaults() }

func (c *Config) applyDefaults() {
	if c.BaseDir == "" {
		c.BaseDir = "~/radio"
	}
	if c.Output.Backend == "" {
		c.Output.Backend = BackendPiFmRds
	}
	if c.Output.PiFmRds.Binary == "" {
		c.Output.PiFmRds.Binary = "pi_fm_rds"
	}
	if c.Output.PiFmRds.PS == "" {
		c.Output.PiFmRds.PS = "RADIO"
	}
	if c.Output.Bluetooth.WaitInterval.Duration == 0 {
		c.Output.Bluetooth.WaitInterval.Duration = 10 * time.Second
	}
	if c.WebUI.Addr == "" {
		c.WebUI.Addr = ":8080"
	}
	if c.Retention.MaxDailyPerFeed == 0 {
		c.Retention.MaxDailyPerFeed = 5
	}
	if c.Retention.MaxWeeklyPerFeed == 0 {
		c.Retention.MaxWeeklyPerFeed = 8
	}
	if c.Retention.MaxBackupDaily == 0 {
		c.Retention.MaxBackupDaily = 25
	}
	if c.Retention.MaxBackupWeekly == 0 {
		c.Retention.MaxBackupWeekly = 50
	}
}

// expandPaths resolves a leading ~ in BaseDir (and the optional external media
// dir) to the user's home directory.
func (c *Config) expandPaths() error {
	expanded, err := expandHome(c.BaseDir)
	if err != nil {
		return err
	}
	c.BaseDir = expanded

	if c.Library.ExternalDir != "" {
		ext, err := expandHome(c.Library.ExternalDir)
		if err != nil {
			return err
		}
		c.Library.ExternalDir = ext
	}
	return nil
}

func expandHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home dir for %q: %w", p, err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// Validate checks the config for internal consistency. It assumes defaults
// have already been applied.
func (c *Config) Validate() error {
	if c.BaseDir == "" {
		return fmt.Errorf("base_dir is empty")
	}

	switch c.Output.Backend {
	case BackendPiFmRds:
		if c.Output.PiFmRds.Freq <= 0 {
			return fmt.Errorf("output.pifmrds.freq must be > 0 when backend is %q", BackendPiFmRds)
		}
		if len(c.Output.PiFmRds.PS) > 8 {
			return fmt.Errorf("output.pifmrds.ps %q exceeds RDS limit of 8 characters", c.Output.PiFmRds.PS)
		}
	case BackendBluetooth:
		// no required fields; sink is discovered at runtime
	default:
		return fmt.Errorf("output.backend %q is not one of %q, %q", c.Output.Backend, BackendPiFmRds, BackendBluetooth)
	}

	seenFeed := map[string]bool{}
	for i, f := range c.Feeds {
		if f.URL == "" {
			return fmt.Errorf("feeds[%d]: url is empty", i)
		}
		if !f.Category.valid() {
			return fmt.Errorf("feeds[%d] (%s): invalid category %q", i, f.URL, f.Category)
		}
		if f.Name == "" {
			return fmt.Errorf("feeds[%d] (%s): name is empty", i, f.URL)
		}
		if strings.ContainsAny(f.Name, `/\`) {
			return fmt.Errorf("feeds[%d]: name %q must not contain path separators", i, f.Name)
		}
		if f.Retain < 0 {
			return fmt.Errorf("feeds[%d] (%s): retain must be >= 0", i, f.Name)
		}
		key := string(f.Category) + "/" + f.Name
		if seenFeed[key] {
			return fmt.Errorf("duplicate feed destination %q", key)
		}
		seenFeed[key] = true
	}

	if len(c.Playlist.Blocks) == 0 {
		return fmt.Errorf("playlist.blocks is empty")
	}
	if err := validateBlocks("playlist.blocks", c.Playlist.Blocks); err != nil {
		return err
	}
	if c.Playlist.NoRepeatWithin < 0 {
		return fmt.Errorf("playlist.no_repeat_within must be >= 0")
	}
	for b, w := range c.Playlist.Weights {
		if !b.IsContent() {
			return fmt.Errorf("playlist.weights: %q is not a content block", b)
		}
		if w < 0 {
			return fmt.Errorf("playlist.weights[%s] must be >= 0", b)
		}
	}

	for i, w := range c.Schedule {
		if strings.TrimSpace(w.When) == "" {
			return fmt.Errorf("schedule[%d]: when is empty", i)
		}
		if len(w.Blocks) == 0 {
			return fmt.Errorf("schedule[%d] (%s): blocks is empty", i, w.When)
		}
		if err := validateBlocks(fmt.Sprintf("schedule[%d].blocks", i), w.Blocks); err != nil {
			return err
		}
	}

	if c.Retention.MaxDailyPerFeed <= 0 ||
		c.Retention.MaxWeeklyPerFeed <= 0 ||
		c.Retention.MaxBackupDaily <= 0 ||
		c.Retention.MaxBackupWeekly <= 0 {
		return fmt.Errorf("retention caps must all be > 0")
	}

	if c.WebUI.Enabled {
		if _, _, err := net.SplitHostPort(c.WebUI.Addr); err != nil {
			return fmt.Errorf("webui.addr %q is not a valid listen address: %w", c.WebUI.Addr, err)
		}
	}

	return nil
}

func validateBlocks(field string, blocks []Block) error {
	for _, b := range blocks {
		if !b.valid() {
			return fmt.Errorf("%s: unknown block %q", field, b)
		}
	}
	return nil
}
