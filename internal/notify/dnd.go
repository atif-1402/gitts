package notify

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DNDState is the normalized DND outcome.
const (
	DNDStateOn      = "on"
	DNDStateOff     = "off"
	DNDStateUnknown = "unknown"
)

// DNDStatus reports how Do Not Disturb was determined.
type DNDStatus struct {
	On         bool           `json:"on"`
	State      string         `json:"state"`  // on | off | unknown
	Source     string         `json:"source"` // detector name, or "none"
	Reason     string         `json:"reason,omitempty"`
	Skipped    []DetectorSkip `json:"skipped,omitempty"`
	Warning    string         `json:"warning,omitempty"` // set when state is unknown
	ServerName string         `json:"server_name,omitempty"`
}

// DetectorSkip records why a detector was not consulted.
type DetectorSkip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Detector is one DND detection strategy.
type Detector struct {
	Name string
	// Check reports applicability and (if applicable) the DND answer.
	// applicable=false means the detector must not be consulted for this
	// environment. answered=false with applicable=true means it was
	// applicable but errored (so other applicable detectors may be tried).
	Check func(context.Context) (r DetectorResult)
}

// DetectorResult is the outcome of a detector check.
type DetectorResult struct {
	Applicable bool
	Answered   bool
	On         bool
	Reason     string
}

// DND asks the desktop whether Do Not Disturb is on.
//
// Detection is selected by notification server name and desktop environment,
// not by a blind first-match order. A detector that is not applicable is
// skipped (never consulted). An applicable detector that errors may fall
// through only to other applicable detectors. If no applicable detector
// answers, state is unknown and behaviour treats DND as off.
type DND struct {
	ServerName string // from GetServerInformation; empty when unknown
	Desktop    string // XDG_CURRENT_DESKTOP override (tests); empty reads env

	// Detectors overrides the built-in selection (tests).
	Detectors []Detector

	// Injectable hooks (tests / legacy).
	LookPath  func(string) (string, error)
	Run       func(ctx context.Context, name string, args ...string) ([]byte, error)
	ReadFile  func(string) ([]byte, error)
	Stat      func(string) (os.FileInfo, error)
	QuietPath string
	Timeout   time.Duration
}

// NewDND builds the default DND detector for the given notification server
// name (from GetServerInformation). An empty server name means unknown.
func NewDND(serverName string) DND {
	return DND{
		ServerName: serverName,
		LookPath:   exec.LookPath,
		Run:        runCommand,
		ReadFile:   os.ReadFile,
		Stat:       os.Stat,
		Timeout:    2 * time.Second,
	}
}

// On reports whether Do Not Disturb is on right now. Unknown is treated as off.
func (d DND) On(ctx context.Context) bool { return d.Detect(ctx).On }

// Detect determines DND state and reports the full decision.
func (d DND) Detect(ctx context.Context) DNDStatus {
	dets := d.detectors()
	st := DNDStatus{ServerName: d.serverName(), Source: "none", State: DNDStateUnknown}

	anyApplicable := false
	for _, det := range dets {
		if det.Check == nil {
			continue
		}
		r := det.Check(ctx)
		if !r.Applicable {
			st.Skipped = append(st.Skipped, DetectorSkip{Name: det.Name, Reason: r.Reason})
			continue
		}
		anyApplicable = true
		if r.Answered {
			state := DNDStateOff
			if r.On {
				state = DNDStateOn
			}
			st.On = r.On
			st.State = state
			st.Source = det.Name
			st.Reason = r.Reason
			st.Warning = ""
			return st
		}
		// Applicable but errored: record and fall through to other applicable detectors.
		st.Skipped = append(st.Skipped, DetectorSkip{Name: det.Name, Reason: r.Reason})
	}

	st.On = false
	st.State = DNDStateUnknown
	st.Source = "none"
	if anyApplicable {
		st.Warning = "DND detectors were applicable but none answered; treating DND as off"
		st.Reason = st.Warning
	} else {
		st.Warning = "no applicable DND detector for this desktop/server; treating DND as off"
		st.Reason = st.Warning
	}
	return st
}

func (d DND) detectors() []Detector {
	if len(d.Detectors) > 0 {
		return d.Detectors
	}
	// Legacy compatibility: old callers set LookPath/Run/ReadFile/QuietPath
	// without ServerName or Detectors. Preserve the old omarchy/quickshell
	// behavior for that case.
	if d.ServerName == "" && d.Desktop == "" && (d.LookPath != nil || d.Run != nil || d.ReadFile != nil || d.QuietPath != "") {
		return []Detector{{Name: "omarchy-quickshell", Check: d.checkOmarchy}}
	}
	return []Detector{
		{Name: "freedesktop-inhibited", Check: d.checkFreedesktopInhibited},
		{Name: "quickshell", Check: d.checkOmarchy},
		{Name: "mako", Check: d.checkMako},
		{Name: "dunst", Check: d.checkDunst},
		{Name: "swaync", Check: d.checkSwayNC},
		{Name: "gnome", Check: d.checkGNOME},
	}
}

func (d DND) serverName() string { return strings.TrimSpace(d.ServerName) }
func (d DND) desktop() string {
	if d.Desktop != "" {
		return d.Desktop
	}
	return os.Getenv("XDG_CURRENT_DESKTOP")
}
func (d DND) timeout() time.Duration {
	if d.Timeout > 0 {
		return d.Timeout
	}
	return 2 * time.Second
}
func (d DND) look() LookPathFunc {
	if d.LookPath != nil {
		return d.LookPath
	}
	return exec.LookPath
}
func (d DND) run() RunFunc {
	if d.Run != nil {
		return d.Run
	}
	return runCommand
}
func (d DND) read() func(string) ([]byte, error) {
	if d.ReadFile != nil {
		return d.ReadFile
	}
	return os.ReadFile
}
func (d DND) stat() func(string) (os.FileInfo, error) {
	if d.Stat != nil {
		return d.Stat
	}
	return os.Stat
}

func (d DND) hasDesktop(token string) bool {
	token = strings.ToLower(strings.TrimSpace(token))
	for _, part := range strings.Split(d.desktop(), ":") {
		if strings.ToLower(strings.TrimSpace(part)) == token {
			return true
		}
	}
	return false
}

func (d DND) serverContains(token string) bool {
	return strings.Contains(strings.ToLower(d.serverName()), strings.ToLower(token))
}

func (d DND) quietPath() string {
	if d.QuietPath != "" {
		return d.QuietPath
	}
	stateHome := os.Getenv("XDG_STATE_HOME")
	if stateHome == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			home = "."
		}
		stateHome = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(stateHome, "omarchy", "notifications", "quiet.json")
}

func (d DND) quietPathExists() bool {
	_, err := d.stat()(d.quietPath())
	return err == nil
}

func (d DND) omarchyShellExists() bool {
	_, err := d.look()("omarchy-shell")
	return err == nil
}

func (d DND) checkOmarchy(ctx context.Context) DetectorResult {
	serverQuick := d.serverContains("quickshell")
	shell := d.omarchyShellExists()
	quiet := d.quietPathExists()
	applicable := serverQuick || shell || quiet
	if !applicable {
		return DetectorResult{Reason: "not quickshell/Omarchy (server name does not contain \"quickshell\", no omarchy-shell command, no quiet.json)"}
	}
	why := []string{}
	if serverQuick {
		why = append(why, "server contains \"quickshell\"")
	}
	if shell {
		why = append(why, "omarchy-shell found")
	}
	if quiet {
		why = append(why, "quiet.json exists")
	}
	appReason := "applicable: " + strings.Join(why, ", ")

	// Prefer the live omarchy-shell query when available.
	if shell {
		cctx, cancel := context.WithTimeout(ctx, d.timeout())
		out, err := d.run()(cctx, "omarchy-shell", "notifications", "isDnd")
		cancel()
		if err == nil {
			switch strings.TrimSpace(string(out)) {
			case "on":
				return DetectorResult{Applicable: true, Answered: true, On: true, Reason: appReason + "; omarchy-shell reports on"}
			case "off":
				return DetectorResult{Applicable: true, Answered: true, On: false, Reason: appReason + "; omarchy-shell reports off"}
			}
			// Unexpected output falls through to quiet.json when available.
		} else {
			// Command errored; fall through to quiet.json if present.
			if !quiet {
				return DetectorResult{Applicable: true, Answered: false, Reason: appReason + "; omarchy-shell query failed: " + err.Error()}
			}
		}
	}

	// Fallback: Omarchy/quickshell notification state file.
	b, err := d.read()(d.quietPath())
	if err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: appReason + "; quiet.json unreadable: " + err.Error()}
	}
	var state struct {
		DND bool `json:"dnd"`
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: appReason + "; quiet.json invalid: " + err.Error()}
	}
	return DetectorResult{Applicable: true, Answered: true, On: state.DND, Reason: appReason + "; quiet.json dnd=" + boolStr(state.DND)}
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func (d DND) checkFreedesktopInhibited(ctx context.Context) DetectorResult {
	// Probe for the property; only applicable when the server actually exposes it.
	if _, err := d.look()("gdbus"); err != nil {
		return DetectorResult{Reason: "gdbus not available to probe Inhibited property"}
	}
	cctx, cancel := context.WithTimeout(ctx, d.timeout())
	out, err := d.run()(cctx, "gdbus", "call", "--session", "--dest", "org.freedesktop.Notifications", "--object-path", "/org/freedesktop/Notifications", "--method", "org.freedesktop.DBus.Properties.Get", "org.freedesktop.Notifications", "Inhibited")
	cancel()
	if err != nil {
		// Property/method not exposed or call failed => not applicable / cannot probe.
		return DetectorResult{Reason: "Inhibited property not exposed or probe failed: " + err.Error()}
	}
	s := strings.ToLower(string(out))
	if strings.Contains(s, "true") {
		return DetectorResult{Applicable: true, Answered: true, On: true, Reason: "org.freedesktop.Notifications.Inhibited=true"}
	}
	if strings.Contains(s, "false") {
		return DetectorResult{Applicable: true, Answered: true, On: false, Reason: "org.freedesktop.Notifications.Inhibited=false"}
	}
	return DetectorResult{Applicable: true, Answered: false, Reason: "Inhibited property returned unexpected value: " + strings.TrimSpace(string(out))}
}

func (d DND) checkMako(ctx context.Context) DetectorResult {
	if !d.serverContains("mako") {
		return DetectorResult{Reason: "server is not mako"}
	}
	if _, err := d.look()("makoctl"); err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: "server is mako but makoctl not found"}
	}
	cctx, cancel := context.WithTimeout(ctx, d.timeout())
	out, err := d.run()(cctx, "makoctl", "mode")
	cancel()
	if err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: "makoctl mode failed: " + err.Error()}
	}
	for _, line := range strings.Split(strings.ToLower(string(out)), "\n") {
		f := strings.TrimSpace(line)
		if f == "do-not-disturb" || f == "dnd" {
			return DetectorResult{Applicable: true, Answered: true, On: true, Reason: "server is mako; makoctl mode reports dnd"}
		}
	}
	return DetectorResult{Applicable: true, Answered: true, On: false, Reason: "server is mako; makoctl mode has no dnd mode"}
}

func (d DND) checkDunst(ctx context.Context) DetectorResult {
	if !d.serverContains("dunst") {
		return DetectorResult{Reason: "server is not dunst"}
	}
	if _, err := d.look()("dunstctl"); err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: "server is dunst but dunstctl not found"}
	}
	cctx, cancel := context.WithTimeout(ctx, d.timeout())
	out, err := d.run()(cctx, "dunstctl", "is-paused")
	cancel()
	if err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: "dunstctl is-paused failed: " + err.Error()}
	}
	switch strings.TrimSpace(strings.ToLower(string(out))) {
	case "true":
		return DetectorResult{Applicable: true, Answered: true, On: true, Reason: "server is dunst; dunstctl is-paused=true"}
	case "false":
		return DetectorResult{Applicable: true, Answered: true, On: false, Reason: "server is dunst; dunstctl is-paused=false"}
	default:
		return DetectorResult{Applicable: true, Answered: false, Reason: "dunstctl is-paused returned unexpected output: " + strings.TrimSpace(string(out))}
	}
}

func (d DND) checkSwayNC(ctx context.Context) DetectorResult {
	name := strings.ToLower(d.serverName())
	isSwayNC := strings.Contains(name, "swaync") || strings.Contains(name, "swaynotificationcenter")
	if !isSwayNC {
		return DetectorResult{Reason: "server is not swaync/SwayNotificationCenter"}
	}
	if _, err := d.look()("swaync-client"); err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: "server is swaync but swaync-client not found"}
	}
	cctx, cancel := context.WithTimeout(ctx, d.timeout())
	out, err := d.run()(cctx, "swaync-client", "-D")
	cancel()
	if err != nil {
		return DetectorResult{Applicable: true, Answered: false, Reason: "swaync-client -D failed: " + err.Error()}
	}
	switch strings.TrimSpace(strings.ToLower(string(out))) {
	case "true":
		return DetectorResult{Applicable: true, Answered: true, On: true, Reason: "server is swaync; swaync-client -D=true"}
	case "false":
		return DetectorResult{Applicable: true, Answered: true, On: false, Reason: "server is swaync; swaync-client -D=false"}
	default:
		return DetectorResult{Applicable: true, Answered: false, Reason: "swaync-client -D returned unexpected output: " + strings.TrimSpace(string(out))}
	}
}

func (d DND) checkGNOME(ctx context.Context) DetectorResult {
	serverMatch := d.serverContains("gnome-shell")
	desktopMatch := d.hasDesktop("gnome")
	if !serverMatch && !desktopMatch {
		return DetectorResult{Reason: "not GNOME (server is not gnome-shell and XDG_CURRENT_DESKTOP has no GNOME)"}
	}
	if _, err := d.look()("gsettings"); err != nil {
		return DetectorResult{Reason: "GNOME desktop/server matched but gsettings not found"}
	}
	// Probe schema key existence / readability (do not assume).
	cctx, cancel := context.WithTimeout(ctx, d.timeout())
	out, err := d.run()(cctx, "gsettings", "get", "org.gnome.desktop.notifications", "show-banners")
	cancel()
	if err != nil {
		return DetectorResult{Reason: "GNOME gsettings schema/key unavailable: " + err.Error()}
	}
	switch strings.TrimSpace(strings.ToLower(string(out))) {
	case "false":
		why := "gsettings show-banners=false"
		if serverMatch {
			why = "server is gnome-shell; " + why
		} else {
			why = "XDG_CURRENT_DESKTOP contains GNOME; " + why
		}
		return DetectorResult{Applicable: true, Answered: true, On: true, Reason: why}
	case "true":
		why := "gsettings show-banners=true"
		if serverMatch {
			why = "server is gnome-shell; " + why
		} else {
			why = "XDG_CURRENT_DESKTOP contains GNOME; " + why
		}
		return DetectorResult{Applicable: true, Answered: true, On: false, Reason: why}
	default:
		return DetectorResult{Applicable: true, Answered: false, Reason: "gsettings returned unexpected output: " + strings.TrimSpace(string(out))}
	}
}

// LookPathFunc looks up an executable on PATH.
type LookPathFunc func(string) (string, error)

// RunFunc runs a command and returns its output.
type RunFunc func(ctx context.Context, name string, args ...string) ([]byte, error)

// StartupCheck logs a single warning when DND detection is unavailable.
func (d DND) StartupCheck(ctx context.Context, log *slog.Logger) DNDStatus {
	st := d.Detect(ctx)
	if log == nil {
		return st
	}
	if st.State == DNDStateUnknown {
		log.Warn("dnd detection unavailable; treating DND as off", "warning", st.Warning, "server", st.ServerName)
	} else {
		log.Debug("dnd detection", "state", st.State, "source", st.Source, "reason", st.Reason)
	}
	return st
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// --- compatibility wrappers (used by older tests) ---

func detectFreedesktopInhibited(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	d := DND{ServerName: "unknown", LookPath: look, Run: run, Timeout: timeout}
	r := d.checkFreedesktopInhibited(ctx)
	return r.On, r.Applicable && r.Answered
}

func detectMako(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	d := DND{ServerName: "mako", LookPath: look, Run: run, Timeout: timeout}
	r := d.checkMako(ctx)
	return r.On, r.Answered
}

func detectDunst(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	d := DND{ServerName: "dunst", LookPath: look, Run: run, Timeout: timeout}
	r := d.checkDunst(ctx)
	return r.On, r.Answered
}

func detectSwayNC(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	d := DND{ServerName: "swaync", LookPath: look, Run: run, Timeout: timeout}
	r := d.checkSwayNC(ctx)
	return r.On, r.Answered
}

func detectGNOME(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	d := DND{ServerName: "gnome-shell", LookPath: look, Run: run, Timeout: timeout}
	r := d.checkGNOME(ctx)
	return r.On, r.Answered
}
