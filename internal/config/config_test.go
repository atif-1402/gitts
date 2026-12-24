package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// TestDefaultTOMLMatchesDefaults keeps the commented file written by
// `gitts config init` honest: decode it into a zero Config (so an omitted key
// shows up as a difference) and compare with Defaults().
func TestDefaultTOMLMatchesDefaults(t *testing.T) {
	fromFile := &Config{}
	if err := toml.Unmarshal([]byte(DefaultTOML), fromFile); err != nil {
		t.Fatalf("DefaultTOML does not parse: %v", err)
	}
	compareConfigs(t, fromFile, Defaults())
}

// compareConfigs reports which top-level field differs, so a drift in the
// commented default file points at the exact key. %#v is used because it
// distinguishes a nil slice from an empty one.
func compareConfigs(t *testing.T, got, want *Config) {
	t.Helper()
	rvGot := reflect.ValueOf(got).Elem()
	rvWant := reflect.ValueOf(want).Elem()
	for i := 0; i < rvGot.NumField(); i++ {
		g := rvGot.Field(i).Interface()
		w := rvWant.Field(i).Interface()
		if !reflect.DeepEqual(g, w) {
			t.Errorf("field %s drifted:\n got: %#v\nwant: %#v", rvGot.Type().Field(i).Name, g, w)
		}
	}
}

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope.toml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load(missing): %v", err)
	}
	if cfg.Path != path {
		t.Errorf("Path = %q, want %q", cfg.Path, path)
	}
	cfg.Path = "" // Path is metadata, not config: compare the values only.
	compareConfigs(t, cfg, Defaults())
}

func TestLoadPartialFileOverlaysDefaults(t *testing.T) {
	path := writeConfig(t, "[sound]\nvolume = 60\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Sound.Volume != 60 {
		t.Errorf("Sound.Volume = %d, want 60", cfg.Sound.Volume)
	}
	if cfg.GitHub.Host != "github.com" {
		t.Errorf("untouched key lost its default: GitHub.Host = %q", cfg.GitHub.Host)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	path := writeConfig(t, "[sound]\nvolume = 250\n")
	if _, err := Load(path); err == nil {
		t.Fatal("Load(volume=250) succeeded, want validation error")
	} else if !strings.Contains(err.Error(), "sound.volume") {
		t.Errorf("error %q does not name the offending key", err)
	}
}

func TestLoadRejectsSyntaxError(t *testing.T) {
	path := writeConfig(t, "[sound\nvolume = 1\n")
	if _, err := Load(path); err == nil {
		t.Fatal("Load(broken TOML) succeeded, want parse error")
	}
}

func TestCheckReportsUnknownKeyWithPosition(t *testing.T) {
	path := writeConfig(t, "# a typo\n[sound]\nvolum = 60\n")
	issues, err := Check(path)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("got %d issues, want 1: %+v", len(issues), issues)
	}
	is := issues[0]
	if is.Line != 3 {
		t.Errorf("Line = %d, want 3 ( %+v )", is.Line, is)
	}
	if !strings.Contains(is.Message, "volum") {
		t.Errorf("Message %q does not mention the unknown key", is.Message)
	}
}

func TestCheckReportsSemanticProblemWithoutPosition(t *testing.T) {
	path := writeConfig(t, "[sound]\nvolume = 250\n")
	issues, err := Check(path)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(issues) != 1 {
		t.Fatalf("got %d issues, want 1: %+v", len(issues), issues)
	}
	if issues[0].Line != 0 {
		t.Errorf("Line = %d, want 0 for a semantic issue", issues[0].Line)
	}
	if !strings.Contains(issues[0].Message, "sound.volume") {
		t.Errorf("Message %q does not name the key", issues[0].Message)
	}
}

func TestCheckMissingFile(t *testing.T) {
	if _, err := Check(filepath.Join(t.TempDir(), "absent.toml")); !os.IsNotExist(err) {
		t.Errorf("Check(missing) err = %v, want fs.ErrNotExist", err)
	}
}

func TestCheckAcceptsDefaultFile(t *testing.T) {
	path := writeConfig(t, DefaultTOML)
	issues, err := Check(path)
	if err != nil {
		t.Fatalf("Check(DefaultTOML): %v", err)
	}
	if len(issues) != 0 {
		t.Errorf("DefaultTOML has issues: %+v", issues)
	}
}

func TestInitRefusesOverwriteThenForceWorks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	if err := Init(path, false); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := Init(path, false); err == nil {
		t.Error("Init over an existing file succeeded, want refusal")
	}
	if err := Init(path, true); err != nil {
		t.Fatalf("Init(force): %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != DefaultTOML {
		t.Error("written file differs from DefaultTOML")
	}
}

func TestParseQuietHours(t *testing.T) {
	tests := []struct {
		in         string
		start, end int
		wantErr    bool
	}{
		{in: "", start: 0, end: 0},
		{in: "23:00-07:00", start: 23 * 60, end: 7 * 60},
		{in: "09:30-17:45", start: 9*60 + 30, end: 17*60 + 45},
		{in: "24:00-07:00", wantErr: true},
		{in: "23:60-07:00", wantErr: true},
		{in: "23:00", wantErr: true},
		{in: "eleven-o-clock-noon", wantErr: true},
	}
	for _, tt := range tests {
		start, end, err := ParseQuietHours(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("ParseQuietHours(%q) = %d,%d,nil, want error", tt.in, start, end)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseQuietHours(%q): %v", tt.in, err)
			continue
		}
		if start != tt.start || end != tt.end {
			t.Errorf("ParseQuietHours(%q) = %d,%d, want %d,%d", tt.in, start, end, tt.start, tt.end)
		}
	}
}

func TestProblems(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string // substring of the expected problem, empty means valid
	}{
		{"defaults are valid", func(*Config) {}, ""},
		{"host with scheme", func(c *Config) { c.GitHub.Host = "https://github.com" }, "github.host"},
		{"empty host", func(c *Config) { c.GitHub.Host = "" }, "github.host"},
		{"tiny min interval", func(c *Config) { c.Poll.MinInterval = 1 }, "poll.min_interval"},
		{"slow below min", func(c *Config) { c.Poll.SlowInterval = 30 }, "poll.slow_interval"},
		{"bad volume", func(c *Config) { c.Sound.Volume = -1 }, "sound.volume"},
		{"bad icon mode", func(c *Config) { c.Icons.Mode = "svg" }, "icons.mode"},
		{"bad preview", func(c *Config) { c.TUI.Preview = "left" }, "tui.preview"},
		{"bad tab", func(c *Config) { c.TUI.DefaultTab = "home" }, "tui.default_tab"},
		{"bad quiet hours", func(c *Config) { c.Notify.QuietHours = "25:00-10:00" }, "notify.quiet_hours"},
		{"bad glob", func(c *Config) { c.Filters.MuteRepos = []string{"[unclosed"} }, "filters.mute_repos"},
		{"rule without match", func(c *Config) {
			c.Rules = []Rule{{Action: RuleAction{Priority: "high"}}}
		}, "rules[0].match"},
		{"rule bad priority", func(c *Config) {
			c.Rules = []Rule{{Match: RuleMatch{Reason: "mention"}, Action: RuleAction{Priority: "urgent"}}}
		}, "rules[0].action.priority"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Defaults()
			tt.mutate(cfg)
			problems := cfg.Problems()
			if tt.want == "" {
				if len(problems) != 0 {
					t.Fatalf("unexpected problems: %v", problems)
				}
				return
			}
			found := false
			for _, p := range problems {
				if strings.Contains(p, tt.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("no problem mentioning %q in %v", tt.want, problems)
			}
		})
	}
}

func TestXDGPathsHonourEnvironment(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-config")
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state")
	t.Setenv("XDG_DATA_HOME", "/tmp/xdg-data")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/xdg-run")

	if got := File(); got != "/tmp/xdg-config/gitts/config.toml" {
		t.Errorf("File() = %q", got)
	}
	if got := StorePath(); got != "/tmp/xdg-data/gitts/gitts.db" {
		t.Errorf("StorePath() = %q", got)
	}
	if got := SocketPath(); got != "/tmp/xdg-run/gitts.sock" {
		t.Errorf("SocketPath() = %q", got)
	}
	if got := StateDir(); got != "/tmp/xdg-state/gitts" {
		t.Errorf("StateDir() = %q", got)
	}
}

// writeConfig writes content to a config file in a temp dir and returns its path.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}
