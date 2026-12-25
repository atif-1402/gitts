// Package config loads, defaults and validates gitts' TOML configuration
// (~/.config/gitts/config.toml). Every value has a sane default, so the file
// itself is optional.
package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/atif-1402/gitts/internal/icons"
)

// Config is the whole configuration tree. Zero value is not usable; start from
// Defaults and decode the file over it (see Load).
type Config struct {
	GitHub  GitHubConfig  `toml:"github"`
	Poll    PollConfig    `toml:"poll"`
	Notify  NotifyConfig  `toml:"notify"`
	Sound   SoundConfig   `toml:"sound"`
	Icons   IconsConfig   `toml:"icons"`
	Open    OpenConfig    `toml:"open"`
	Filters FiltersConfig `toml:"filters"`
	Rules   []Rule        `toml:"rules"`
	TUI     TUIConfig     `toml:"tui"`

	// Path is where this config was loaded from. It is not part of the file.
	Path string `toml:"-"`
	// LoadWarnings are non-fatal issues noticed while loading (e.g. deprecated keys).
	LoadWarnings []string `toml:"-"`
}

// GitHubConfig selects the API/web host (github.com or a GitHub Enterprise
// host, without scheme or path).
type GitHubConfig struct {
	Host string `toml:"host"`
}

// PollConfig controls how often the daemon talks to GitHub.
type PollConfig struct {
	// MinInterval is the inbox poll floor in seconds. The poller never goes
	// below GitHub's X-Poll-Interval either, whichever is stricter.
	MinInterval int `toml:"min_interval"`
	// SlowInterval is the cadence for the slower sources (my PRs, issues,
	// discussions, review requests) in seconds.
	SlowInterval int `toml:"slow_interval"`
}

// NotifyConfig controls desktop notifications.
type NotifyConfig struct {
	Enabled         bool              `toml:"enabled"`
	Backend         string            `toml:"backend"`        // auto | dbus | notify-send
	MaxIndividual   int               `toml:"max_individual"` // more new items than this per poll -> one summary card
	TimeoutMS       int               `toml:"timeout_ms"`     // expiry for normal notifications
	OpenMarksRead   bool              `toml:"open_marks_read"`
	ReplaceExisting bool              `toml:"replace_existing"` // update a visible card instead of stacking
	PriorityReasons []string          `toml:"priority_reasons"`
	QuietHours      string            `toml:"quiet_hours"` // "HH:MM-HH:MM", empty disables
	ExtraHints      map[string]string `toml:"extra_hints"` // optional server-specific D-Bus hints
}

// SoundConfig controls the chime.
type SoundConfig struct {
	Enabled bool   `toml:"enabled"`
	Volume  int    `toml:"volume"`  // 0-100; the synthesised default chime is deliberately quiet
	File    string `toml:"file"`    // optional .wav/.ogg/.mp3 override
	Command string `toml:"command"` // player override; empty means pw-play, paplay, aplay
}

// IconsConfig controls notification and TUI glyphs.
type IconsConfig struct {
	Mode    string `toml:"mode"`    // image | nerd | none
	File    string `toml:"file"`    // optional icon override
	TUI     string `toml:"tui"`     // nerd | unicode | ascii
	Padding int    `toml:"padding"` // spaces printed after every glyph; 0 means the default
}

// OpenConfig controls what "open" means.
type OpenConfig struct {
	Command         string `toml:"command"`          // default: xdg-open (then gio open, sensible-browser)
	TerminalCommand string `toml:"terminal_command"` // "Open gitts" action on summary cards
}

// FiltersConfig holds the always-applied mutes. Muted items are still stored,
// they just never notify.
type FiltersConfig struct {
	MuteRepos   []string `toml:"mute_repos"` // globs, e.g. "someorg/noisy-*"
	MuteReasons []string `toml:"mute_reasons"`
	MuteAuthors []string `toml:"mute_authors"` // e.g. "dependabot[bot]"
}

// Rule is one entry of the optional rule engine; first match wins (M6).
type Rule struct {
	Match  RuleMatch  `toml:"match"`
	Action RuleAction `toml:"action"`
}

// RuleMatch selects items. Empty fields do not constrain.
type RuleMatch struct {
	Repo   string `toml:"repo"` // glob
	Reason string `toml:"reason"`
	Kind   string `toml:"kind"`
	Actor  string `toml:"actor"`
}

// RuleAction says what to do with a matched item.
type RuleAction struct {
	Priority string `toml:"priority"` // high | normal | low
	Sound    string `toml:"sound"`    // named chime, "default" or "none"
	Sticky   bool   `toml:"sticky"`
}

// TUIConfig controls the dashboard.
type TUIConfig struct {
	Preview    string            `toml:"preview"`     // right | bottom | off
	DefaultTab string            `toml:"default_tab"` // inbox | reviews | prs | issues | discussions | done
	Density    string            `toml:"density"`     // comfortable | compact
	Selection  string            `toml:"selection"`   // bar | reverse | bg
	Theme      string            `toml:"theme"`       // ansi | catppuccin-mocha | tokyo-night | gruvbox-dark | nord
	Colors     map[string]string `toml:"colors"`      // per-role overrides (hex or ansi index)
}

// Defaults returns the built-in configuration (section 9 of the brief).
func Defaults() *Config {
	return &Config{
		GitHub: GitHubConfig{Host: "github.com"},
		Poll:   PollConfig{MinInterval: 60, SlowInterval: 300},
		Notify: NotifyConfig{
			Enabled:         true,
			Backend:         "auto",
			MaxIndividual:   4,
			TimeoutMS:       15000,
			OpenMarksRead:   true,
			ReplaceExisting: true,
			PriorityReasons: []string{"review_requested", "mention", "team_mention", "assign", "ci_failed", "changes_requested"},
			ExtraHints:      map[string]string{},
		},
		Sound: SoundConfig{Enabled: true, Volume: 25, Command: ""},
		Icons: IconsConfig{Mode: "image", TUI: "nerd", Padding: icons.DefaultPadding},
		Filters: FiltersConfig{
			// Non-nil: the commented default file writes `mute_repos = []`,
			// which decodes to an empty slice, and TestDefaultTOMLMatchesDefaults
			// requires the two to be identical.
			MuteRepos:   []string{},
			MuteReasons: []string{},
			MuteAuthors: []string{"dependabot[bot]"},
		},
		TUI: TUIConfig{Preview: "right", DefaultTab: "inbox", Density: "comfortable", Selection: "bar", Theme: "ansi"},
	}
}

// IconStyle turns the icon settings into the glyph style every renderer uses.
// plain (--plain) suppresses glyphs entirely; the padding falls back to the
// default inside icons.New when it is unset.
func (c *Config) IconStyle(plain bool) icons.Style {
	return icons.New(c.Icons.TUI, c.Icons.Padding, plain)
}

// Problems returns every validation failure as a human-readable line, or nil
// when the configuration is valid. It never mutates the config.
func (c *Config) Problems() []string {
	var p []string
	add := func(format string, args ...any) {
		p = append(p, fmt.Sprintf(format, args...))
	}

	host := c.GitHub.Host
	switch {
	case host == "":
		add("github.host: must not be empty")
	case strings.Contains(host, "://") || strings.ContainsAny(host, "/ "):
		add("github.host: must be a bare host name such as \"github.com\", got %q", host)
	}

	if c.Poll.MinInterval < 10 {
		add("poll.min_interval: must be at least 10 seconds, got %d", c.Poll.MinInterval)
	}
	if c.Poll.SlowInterval < c.Poll.MinInterval {
		add("poll.slow_interval (%d) must be >= poll.min_interval (%d)", c.Poll.SlowInterval, c.Poll.MinInterval)
	}

	if c.Notify.MaxIndividual < 0 {
		add("notify.max_individual: must be >= 0, got %d", c.Notify.MaxIndividual)
	}
	if c.Notify.TimeoutMS <= 0 {
		add("notify.timeout_ms: must be > 0, got %d", c.Notify.TimeoutMS)
	}
	if c.Notify.Backend == "" {
		c.Notify.Backend = "auto"
	}
	if !oneOf(c.Notify.Backend, "auto", "dbus", "notify-send") {
		add("notify.backend: must be auto, dbus or notify-send, got %q", c.Notify.Backend)
	}
	if _, _, err := ParseQuietHours(c.Notify.QuietHours); err != nil {
		add("notify.quiet_hours: %v", err)
	}

	if c.Sound.Volume < 0 || c.Sound.Volume > 100 {
		add("sound.volume: must be 0-100, got %d", c.Sound.Volume)
	}

	if !oneOf(c.Icons.Mode, "image", "nerd", "none") {
		add("icons.mode: must be image, nerd or none, got %q", c.Icons.Mode)
	}
	if !oneOf(c.Icons.TUI, "nerd", "unicode", "ascii") {
		add("icons.tui: must be nerd, unicode or ascii, got %q", c.Icons.TUI)
	}
	if c.Icons.Padding < 0 {
		// 0 means "unset, use the default": a glyph with no padding draws
		// over the next column, which is the bug this setting exists for.
		add("icons.padding: must be >= 0 (0 means the default of %d), got %d",
			icons.DefaultPadding, c.Icons.Padding)
	}

	if !oneOf(c.TUI.Preview, "right", "bottom", "off") {
		add("tui.preview: must be right, bottom or off, got %q", c.TUI.Preview)
	}
	if !oneOf(c.TUI.DefaultTab, "inbox", "reviews", "prs", "issues", "discussions", "done") {
		add("tui.default_tab: must be inbox, reviews, prs, issues, discussions or done, got %q", c.TUI.DefaultTab)
	}

	for _, glob := range c.Filters.MuteRepos {
		if _, err := filepath.Match(glob, ""); err != nil {
			add("filters.mute_repos: invalid glob %q: %v", glob, err)
		}
	}

	for i, r := range c.Rules {
		if r.Match.Repo == "" && r.Match.Reason == "" && r.Match.Kind == "" && r.Match.Actor == "" {
			add("rules[%d].match: set at least one of repo, reason, kind or actor", i)
		}
		if r.Action.Priority != "" && !oneOf(r.Action.Priority, "high", "normal", "low") {
			add("rules[%d].action.priority: must be high, normal or low, got %q", i, r.Action.Priority)
		}
	}
	return p
}

// Validate returns an error listing every problem, or nil if the config is
// valid.
func (c *Config) Validate() error {
	problems := c.Problems()
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("invalid configuration:\n  - %s", strings.Join(problems, "\n  - "))
}

// ParseQuietHours parses "HH:MM-HH:MM" into minutes-since-midnight for the
// start and end. The window may wrap past midnight (23:00-07:00). An empty
// string means "no quiet hours" and returns 0, 0, nil.
func ParseQuietHours(s string) (start, end int, err error) {
	if s == "" {
		return 0, 0, nil
	}
	parts := strings.Split(s, "-")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("want \"HH:MM-HH:MM\", got %q", s)
	}
	start, err = parseClock(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("start: %w", err)
	}
	end, err = parseClock(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("end: %w", err)
	}
	return start, end, nil
}

// parseClock parses "HH:MM" into minutes since midnight.
func parseClock(s string) (int, error) {
	s = strings.TrimSpace(s)
	hhmm := strings.Split(s, ":")
	if len(hhmm) != 2 {
		return 0, fmt.Errorf("want \"HH:MM\", got %q", s)
	}
	var hour, minute int
	if _, err := fmt.Sscanf(hhmm[0], "%d", &hour); err != nil {
		return 0, fmt.Errorf("bad hour in %q", s)
	}
	if _, err := fmt.Sscanf(hhmm[1], "%d", &minute); err != nil {
		return 0, fmt.Errorf("bad minute in %q", s)
	}
	if hour < 0 || hour > 23 {
		return 0, fmt.Errorf("hour out of range in %q", s)
	}
	if minute < 0 || minute > 59 {
		return 0, fmt.Errorf("minute out of range in %q", s)
	}
	return hour*60 + minute, nil
}

// oneOf reports whether v equals one of the allowed values.
func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}
