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

// DNDStatus reports how Do Not Disturb was determined.
type DNDStatus struct {
	On      bool
	Source  string // detector name, or "none"
	Warning string // non-empty when no working detection path was found
}

// Detector is one DND detection strategy.
type Detector struct {
	Name string
	Fn   func(context.Context) (bool, bool) // (on, ok)
}

// DND asks the desktop whether Do Not Disturb is on.
//
// Detection is a pluggable list (first definitive answer wins). Each detector
// has its own timeout. If none works, DND is treated as off and Warning
// explains why; the daemon logs that warning once at startup.
type DND struct {
	Detectors []Detector
	// Legacy fields kept for tests/compat.
	LookPath  func(string) (string, error)
	Run       func(ctx context.Context, name string, args ...string) ([]byte, error)
	ReadFile  func(string) ([]byte, error)
	QuietPath string
	Timeout   time.Duration
}

// NewDND builds the default detector list. Omarchy/Quickshell is one optional
// detector among many; nothing assumes it is present.
func NewDND() DND {
	look := exec.LookPath
	run := runCommand
	read := os.ReadFile
	timeout := 2 * time.Second
	d := DND{LookPath: look, Run: run, ReadFile: read, Timeout: timeout}
	d.Detectors = []Detector{
		{Name: "freedesktop-inhibited", Fn: func(ctx context.Context) (bool, bool) { return detectFreedesktopInhibited(ctx, look, run, timeout) }},
		{Name: "mako", Fn: func(ctx context.Context) (bool, bool) { return detectMako(ctx, look, run, timeout) }},
		{Name: "dunst", Fn: func(ctx context.Context) (bool, bool) { return detectDunst(ctx, look, run, timeout) }},
		{Name: "swaync", Fn: func(ctx context.Context) (bool, bool) { return detectSwayNC(ctx, look, run, timeout) }},
		{Name: "gnome", Fn: func(ctx context.Context) (bool, bool) { return detectGNOME(ctx, look, run, timeout) }},
		{Name: "omarchy-quickshell", Fn: func(ctx context.Context) (bool, bool) { return d.detectOmarchy(ctx) }},
	}
	return d
}

// On reports whether Do Not Disturb is on right now.
func (d DND) On(ctx context.Context) bool { return d.Detect(ctx).On }

// Detect determines DND state and reports which detector answered.
func (d DND) Detect(ctx context.Context) DNDStatus {
	dets := d.Detectors
	if len(dets) == 0 {
		// Back-compat: build from legacy fields.
		d2 := d
		d2.Detectors = nil
		legacy := NewDND()
		legacy.LookPath = d.LookPath
		legacy.Run = d.Run
		legacy.ReadFile = d.ReadFile
		legacy.QuietPath = d.QuietPath
		if d.Timeout > 0 {
			legacy.Timeout = d.Timeout
		}
		// rebuild with injected funcs
		look := legacy.LookPath
		if look == nil {
			look = exec.LookPath
		}
		run := legacy.Run
		if run == nil {
			run = runCommand
		}
		read := legacy.ReadFile
		if read == nil {
			read = os.ReadFile
		}
		timeout := legacy.Timeout
		if timeout <= 0 {
			timeout = 2 * time.Second
		}
		legacy.Detectors = []Detector{
			{Name: "omarchy-quickshell", Fn: func(ctx context.Context) (bool, bool) {
				return (&DND{LookPath: look, Run: run, ReadFile: read, QuietPath: d2.QuietPath, Timeout: timeout}).detectOmarchy(ctx)
			}},
		}
		dets = legacy.Detectors
	}
	for _, det := range dets {
		if det.Fn == nil {
			continue
		}
		on, ok := det.Fn(ctx)
		if ok {
			return DNDStatus{On: on, Source: det.Name}
		}
	}
	return DNDStatus{On: false, Source: "none", Warning: "DND detection unavailable (no detector answered); treating DND as off"}
}

func (d DND) detectOmarchy(ctx context.Context) (bool, bool) {
	look := d.LookPath
	if look == nil {
		look = exec.LookPath
	}
	run := d.Run
	if run == nil {
		run = runCommand
	}
	read := d.ReadFile
	if read == nil {
		read = os.ReadFile
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Second
	}

	if _, err := look("omarchy-shell"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		out, err := run(cctx, "omarchy-shell", "notifications", "isDnd")
		cancel()
		if err == nil {
			switch strings.TrimSpace(string(out)) {
			case "on":
				return true, true
			case "off":
				return false, true
			}
		}
	}
	// Fallback: Quickshell/Omarchy notification state file.
	b, err := read(d.quietPath())
	if err != nil {
		return false, false
	}
	var state struct {
		DND bool `json:"dnd"`
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return false, false
	}
	return state.DND, true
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

func detectFreedesktopInhibited(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	// org.freedesktop.Notifications.Inhibited (spec 1.3+). Best effort.
	if _, err := look("gdbus"); err != nil {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	out, err := run(cctx, "gdbus", "call", "--session", "--dest", "org.freedesktop.Notifications", "--object-path", "/org/freedesktop/Notifications", "--method", "org.freedesktop.DBus.Properties.Get", "org.freedesktop.Notifications", "Inhibited")
	cancel()
	if err != nil {
		return false, false
	}
	s := strings.ToLower(string(out))
	if strings.Contains(s, "true") {
		return true, true
	}
	if strings.Contains(s, "false") {
		return false, true
	}
	return false, false
}

func detectMako(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	if _, err := look("makoctl"); err != nil {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	out, err := run(cctx, "makoctl", "mode")
	cancel()
	if err != nil {
		return false, false
	}
	// mode output lists active modes; "do-not-disturb" (or dnd) indicates DND.
	for _, line := range strings.Split(strings.ToLower(string(out)), "\n") {
		f := strings.TrimSpace(line)
		if f == "do-not-disturb" || f == "dnd" {
			return true, true
		}
	}
	// If makoctl responded, absence of the mode means not DND.
	return false, true
}

func detectDunst(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	if _, err := look("dunstctl"); err != nil {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	out, err := run(cctx, "dunstctl", "is-paused")
	cancel()
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(strings.ToLower(string(out))) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func detectSwayNC(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	if _, err := look("swaync-client"); err != nil {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	out, err := run(cctx, "swaync-client", "-D")
	cancel()
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(strings.ToLower(string(out))) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func detectGNOME(ctx context.Context, look LookPathFunc, run RunFunc, timeout time.Duration) (bool, bool) {
	if _, err := look("gsettings"); err != nil {
		return false, false
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	out, err := run(cctx, "gsettings", "get", "org.gnome.desktop.notifications", "show-banners")
	cancel()
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(strings.ToLower(string(out))) {
	case "false":
		return true, true // banners off == DND
	case "true":
		return false, true
	}
	return false, false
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
	if st.Warning != "" {
		log.Warn("dnd detection unavailable; treating DND as off", "warning", st.Warning)
	} else {
		log.Debug("dnd detection", "on", st.On, "source", st.Source)
	}
	return st
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}
