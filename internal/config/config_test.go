package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return p
}

const minimalBluetooth = `
base_dir = "/tmp/radio"
[output]
backend = "bluetooth"
[[feeds]]
url = "https://example.com/feed.xml"
category = "news"
name = "Example"
retain = 1
[playlist]
blocks = ["MUSIC", "NEWS"]
`

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := Load(writeTemp(t, minimalBluetooth))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Output.Bluetooth.WaitInterval.Duration.Seconds() != 10 {
		t.Errorf("wait_interval default = %v, want 10s", cfg.Output.Bluetooth.WaitInterval.Duration)
	}
	if cfg.Retention.MaxDailyPerFeed != 5 || cfg.Retention.MaxBackupWeekly != 50 {
		t.Errorf("retention defaults not applied: %+v", cfg.Retention)
	}
}

const pifmExample = `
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
no_repeat_within = 20
[playlist.weights]
MUSIC = 3
`

func TestSaveRoundTrip(t *testing.T) {
	path := writeTemp(t, pifmExample)
	cfg, err := Load(path) // base_dir is now expanded to an absolute path
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.BaseDir == "~/radio" {
		t.Fatal("expected base_dir to be expanded after Load")
	}

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `base_dir = "~/radio"`) {
		t.Errorf("Save rewrote base_dir away from its original form:\n%s", raw)
	}
	if !strings.Contains(string(raw), "wait_interval") || !strings.Contains(string(raw), `"10s"`) {
		t.Errorf("Duration did not round-trip as a string:\n%s", raw)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("reload after Save: %v", err)
	}
	if got.Output.PiFmRds.Freq != 103.0 || got.Output.PiFmRds.PS != "KITCHEN" {
		t.Errorf("output not preserved: %+v", got.Output.PiFmRds)
	}
	if len(got.Feeds) != 1 || got.Playlist.Weights[BlockMusic] != 3 {
		t.Errorf("feeds/weights not preserved: %+v / %+v", got.Feeds, got.Playlist.Weights)
	}
	if !got.WebUI.Enabled || got.WebUI.Addr != ":8080" {
		t.Errorf("webui defaults not preserved on round-trip: %+v", got.WebUI)
	}
}

func TestSaveRejectsInvalid(t *testing.T) {
	cfg, err := Load(writeTemp(t, pifmExample))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	cfg.Output.PiFmRds.Freq = 0 // invalid for pifmrds
	if err := Save(filepath.Join(t.TempDir(), "out.toml"), cfg); err == nil {
		t.Fatal("expected Save to reject an invalid config")
	}
}

func TestExampleConfigIsValid(t *testing.T) {
	// The shipped example must always load cleanly.
	cfg, err := Load(filepath.Join("..", "..", "configs", "config.example.toml"))
	if err != nil {
		t.Fatalf("example config failed to load: %v", err)
	}
	if cfg.Output.Backend != BackendPiFmRds {
		t.Errorf("example backend = %q, want %q", cfg.Output.Backend, BackendPiFmRds)
	}
	if len(cfg.Feeds) == 0 {
		t.Error("example config has no feeds")
	}
}

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	got, err := expandHome("~/radio")
	if err != nil {
		t.Fatalf("expandHome: %v", err)
	}
	if want := filepath.Join(home, "radio"); got != want {
		t.Errorf("expandHome(~/radio) = %q, want %q", got, want)
	}
	if got, _ := expandHome("/abs/path"); got != "/abs/path" {
		t.Errorf("expandHome(/abs/path) = %q, want unchanged", got)
	}
}

func TestExternalDirLoadExpandAndRoundTrip(t *testing.T) {
	const withExternal = `
base_dir = "~/radio"
[library]
external_dir = "~/usbmusic"
[output]
backend = "bluetooth"
[playlist]
blocks = ["MUSIC"]
`
	path := writeTemp(t, withExternal)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	home, _ := os.UserHomeDir()
	if want := filepath.Join(home, "usbmusic"); cfg.Library.ExternalDir != want {
		t.Errorf("external_dir not expanded: got %q, want %q", cfg.Library.ExternalDir, want)
	}

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `external_dir = "~/usbmusic"`) {
		t.Errorf("Save rewrote external_dir away from its original ~ form:\n%s", raw)
	}

	// A config without a [library] table still loads (feature off).
	if _, err := Load(writeTemp(t, minimalBluetooth)); err != nil {
		t.Fatalf("config without [library] failed to load: %v", err)
	}
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]string{
		"unknown backend": `
base_dir="/t"
[output]
backend="carrier-pigeon"
[playlist]
blocks=["MUSIC"]
`,
		"pifmrds without freq": `
base_dir="/t"
[output]
backend="pifmrds"
[output.pifmrds]
ps="X"
[playlist]
blocks=["MUSIC"]
`,
		"ps too long": `
base_dir="/t"
[output]
backend="pifmrds"
[output.pifmrds]
freq=100.0
ps="TOOLONGNAME"
[playlist]
blocks=["MUSIC"]
`,
		"bad category": `
base_dir="/t"
[output]
backend="bluetooth"
[[feeds]]
url="https://x/f.xml"
category="sport"
name="X"
[playlist]
blocks=["MUSIC"]
`,
		"empty blocks": `
base_dir="/t"
[output]
backend="bluetooth"
[playlist]
blocks=[]
`,
		"unknown block": `
base_dir="/t"
[output]
backend="bluetooth"
[playlist]
blocks=["DISCO"]
`,
		"feed name with slash": `
base_dir="/t"
[output]
backend="bluetooth"
[[feeds]]
url="https://x/f.xml"
category="news"
name="a/b"
[playlist]
blocks=["MUSIC"]
`,
		"duplicate feed dest": `
base_dir="/t"
[output]
backend="bluetooth"
[[feeds]]
url="https://x/1.xml"
category="news"
name="Dup"
[[feeds]]
url="https://x/2.xml"
category="news"
name="Dup"
[playlist]
blocks=["MUSIC"]
`,
		"unknown top-level key": `
base_dir="/t"
nonsense=true
[output]
backend="bluetooth"
[playlist]
blocks=["MUSIC"]
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(writeTemp(t, body)); err == nil {
				t.Errorf("expected error for %q, got nil", name)
			}
		})
	}
}
