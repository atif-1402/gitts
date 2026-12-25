package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/actions"
	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/notify"
	"github.com/atif-1402/gitts/internal/store"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // pass|warn|fail
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

func (app *App) newDoctorCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check gitts setup and environment",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(app.ConfigPath)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
			defer cancel()
			storePath := config.StorePath()
			if p := os.Getenv("GITTS_DB"); p != "" {
				storePath = p
			}
			checks := runDoctor(ctx, *cfg, storePath)

			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(map[string]any{"checks": checks})
			}

			fails := 0
			for _, c := range checks {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "[%s] %s: %s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
				if c.Hint != "" {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "      fix: %s\n", c.Hint)
				}
				if c.Status == "fail" {
					fails++
				}
			}
			if fails > 0 {
				return &exitError{code: ExitError, msg: fmt.Sprintf("%d check(s) failed", fails)}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output checks as JSON")
	return cmd
}

func runDoctor(ctx context.Context, cfg config.Config, dbPath string) []doctorCheck {
	var checks []doctorCheck
	checks = append(checks, checkAuth(ctx, cfg)...)
	checks = append(checks, checkSessionBus(ctx))
	checks = append(checks, checkNotificationServer(cfg)...)
	checks = append(checks, checkSound(cfg)...)
	checks = append(checks, checkOpener(cfg)...)
	checks = append(checks, checkTerminal()...)
	checks = append(checks, checkDND(ctx))
	checks = append(checks, checkService())
	checks = append(checks, checkStore(ctx, dbPath)...)
	checks = append(checks, checkPath())
	checks = append(checks, checkOldBash())
	return checks
}

func checkAuth(ctx context.Context, cfg config.Config) []doctorCheck {
	host := cfg.GitHub.Host
	client, err := ghapi.New(ghapi.Options{Host: host})
	if err != nil {
		return []doctorCheck{{Name: "auth", Status: "fail", Detail: fmt.Sprintf("github client: %v", err), Hint: "Run `gh auth login` or set GITTS_TOKEN/GITHUB_TOKEN."}}
	}
	page, err := client.ListNotifications(ctx, ghapi.ListOptions{PerPage: 1})
	if err != nil {
		return []doctorCheck{{Name: "auth", Status: "fail", Detail: fmt.Sprintf("notifications not readable on %s: %v", host, err), Hint: "Ensure token has notifications access and run `gh auth login`."}}
	}
	detail := fmt.Sprintf("host=%s notifications readable", host)
	if page.RateLimit.Limit > 0 {
		detail += fmt.Sprintf(" rate=%d/%d remaining", page.RateLimit.Remaining, page.RateLimit.Limit)
	}
	return []doctorCheck{{Name: "auth", Status: "pass", Detail: detail}}
}

func checkSessionBus(ctx context.Context) doctorCheck {
	cmd := exec.CommandContext(ctx, "dbus-send", "--session", "--dest=org.freedesktop.DBus", "--type=method_call", "--print-reply", "/org/freedesktop/DBus", "org.freedesktop.DBus.ListNames")
	if err := cmd.Run(); err != nil {
		return doctorCheck{Name: "session_bus", Status: "warn", Detail: "session D-Bus not reachable", Hint: "Run inside a desktop session with DBUS_SESSION_BUS_ADDRESS set."}
	}
	return doctorCheck{Name: "session_bus", Status: "pass", Detail: "session bus reachable"}
}

func checkNotificationServer(cfg config.Config) []doctorCheck {
	var checks []doctorCheck
	dbusClient, err := notify.Connect(nil)
	if err != nil {
		checks = append(checks, doctorCheck{Name: "notification_server", Status: "warn", Detail: fmt.Sprintf("D-Bus notification server unavailable: %v", err), Hint: "Start a notification daemon, or use notify.backend=notify-send."})
		ns, err2 := notify.NewNotifySendBackend(nil)
		if err2 != nil {
			checks = append(checks, doctorCheck{Name: "backend", Status: "fail", Detail: "no dbus server and notify-send not found", Hint: "Install a notification server or libnotify (notify-send)."})
		} else {
			info := ns.Server()
			_ = ns.Close()
			checks = append(checks, doctorCheck{Name: "backend", Status: "warn", Detail: fmt.Sprintf("active backend would be notify-send (dbus unavailable) version=%s", info.Version), Hint: "For richer actions, run a D-Bus notification server."})
		}
		return checks
	}
	info := dbusClient.Server()
	caps := dbusClient.Capabilities()
	_ = dbusClient.Close()
	checks = append(checks, doctorCheck{Name: "notification_server", Status: "pass", Detail: fmt.Sprintf("%s %s (%s) caps=%s", info.Name, info.Version, info.Vendor, strings.Join(caps, ","))})

	backend := cfg.Notify.Backend
	if backend == "" {
		backend = "auto"
	}
	switch backend {
	case "notify-send":
		checks = append(checks, doctorCheck{Name: "backend", Status: "pass", Detail: "configured backend=notify-send"})
	case "dbus":
		checks = append(checks, doctorCheck{Name: "backend", Status: "pass", Detail: "configured backend=dbus"})
	default:
		why := "dbus available"
		if !contains(caps, "actions") {
			why = "dbus available but missing actions; auto would fall back to notify-send"
		}
		checks = append(checks, doctorCheck{Name: "backend", Status: "pass", Detail: "auto: " + why})
	}
	return checks
}

func contains(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

func checkSound(cfg config.Config) []doctorCheck {
	if !cfg.Sound.Enabled {
		return []doctorCheck{{Name: "sound", Status: "warn", Detail: "sound disabled in config", Hint: "Set sound.enabled=true if you want notification sounds."}}
	}
	if cfg.Sound.Command != "" {
		parts := strings.Fields(cfg.Sound.Command)
		if len(parts) == 0 {
			return []doctorCheck{{Name: "sound", Status: "warn", Detail: "sound.command is empty", Hint: "Set sound.command or leave empty for auto-detect."}}
		}
		if _, err := exec.LookPath(parts[0]); err != nil {
			return []doctorCheck{{Name: "sound", Status: "warn", Detail: fmt.Sprintf("sound command not found: %s", parts[0]), Hint: "Install the command or change sound.command."}}
		}
		return []doctorCheck{{Name: "sound", Status: "pass", Detail: fmt.Sprintf("sound command: %s", parts[0])}}
	}
	for _, p := range []string{"pw-play", "paplay", "aplay", "canberra-gtk-play", "ffplay"} {
		if path, err := exec.LookPath(p); err == nil {
			return []doctorCheck{{Name: "sound", Status: "pass", Detail: fmt.Sprintf("player found: %s (%s)", p, path)}}
		}
	}
	return []doctorCheck{{Name: "sound", Status: "warn", Detail: "no sound player found", Hint: "Install pipewire/pulseaudio-utils/alsa-utils, or set sound.command."}}
}

func checkOpener(cfg config.Config) []doctorCheck {
	if cfg.Open.Command != "" {
		parts := strings.Fields(cfg.Open.Command)
		if _, err := exec.LookPath(parts[0]); err != nil {
			return []doctorCheck{{Name: "opener", Status: "warn", Detail: fmt.Sprintf("open.command not found: %s", parts[0]), Hint: "Fix open.command or leave empty for xdg-open."}}
		}
		return []doctorCheck{{Name: "opener", Status: "pass", Detail: fmt.Sprintf("open.command: %s", parts[0])}}
	}
	for _, c := range []string{"xdg-open", "gio", "sensible-browser"} {
		if p, err := exec.LookPath(c); err == nil {
			_ = actions.NewBrowser("")
			return []doctorCheck{{Name: "opener", Status: "pass", Detail: fmt.Sprintf("opener: %s (%s)", c, p)}}
		}
	}
	return []doctorCheck{{Name: "opener", Status: "warn", Detail: "no URL opener found", Hint: "Install xdg-utils or set open.command."}}
}

func checkTerminal() []doctorCheck {
	if t := os.Getenv("TERMINAL"); t != "" {
		return []doctorCheck{{Name: "terminal", Status: "pass", Detail: fmt.Sprintf("$TERMINAL=%s", t)}}
	}
	for _, c := range []string{"xdg-terminal-exec", "kitty", "alacritty", "foot", "wezterm", "gnome-terminal", "konsole", "xterm"} {
		if p, err := exec.LookPath(c); err == nil {
			return []doctorCheck{{Name: "terminal", Status: "pass", Detail: fmt.Sprintf("terminal: %s (%s)", c, p)}}
		}
	}
	return []doctorCheck{{Name: "terminal", Status: "warn", Detail: "no terminal found for summary 'Open gitts' action", Hint: "Set open.terminal_command or $TERMINAL."}}
}

func checkDND(ctx context.Context) doctorCheck {
	st := notify.NewDND().Detect(ctx)
	if st.Source == "none" {
		return doctorCheck{Name: "dnd", Status: "warn", Detail: "no DND detector answered; treating DND as off", Hint: "This is okay; DND suppression may not work on this desktop."}
	}
	return doctorCheck{Name: "dnd", Status: "pass", Detail: fmt.Sprintf("detector=%s on=%v", st.Source, st.On)}
}

func checkService() doctorCheck {
	return checkServiceWith(
		exec.LookPath,
		func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
		os.UserHomeDir,
	)
}

func checkServiceWith(lookPath func(string) (string, error), run func(string, ...string) ([]byte, error), homeDir func() (string, error)) doctorCheck {
	if _, err := lookPath("systemctl"); err == nil {
		out, _ := run("systemctl", "--user", "is-active", "gitts.service")
		state := strings.TrimSpace(string(out))

		if state == "active" {
			showOut, _ := run("systemctl", "--user", "show", "gitts.service",
				"--property=ActiveState,SubState", "--no-pager")
			props := parseShowProps(string(showOut))
			detail := "systemd user service: active"
			if s := props["SubState"]; s != "" {
				detail = fmt.Sprintf("systemd user service: active (%s)", s)
			}
			return doctorCheck{Name: "service", Status: "pass", Detail: detail}
		}

		if state != "" {
			showOut, _ := run("systemctl", "--user", "show", "gitts.service",
				"--property=ExecStart,ActiveState,SubState,Result,ExecMainStatus,NRestarts", "--no-pager")
			props := parseShowProps(string(showOut))

			journal := "(unavailable)"
			jOut, jErr := run("journalctl", "--user", "-u", "gitts.service", "-n", "5", "--no-pager", "-o", "cat")
			if jErr == nil {
				lines := strings.Split(strings.TrimRight(string(jOut), "\n"), "\n")
				filtered := make([]string, 0, len(lines))
				for _, l := range lines {
					if strings.TrimSpace(l) != "" {
						filtered = append(filtered, l)
					}
				}
				if len(filtered) > 0 {
					journal = strings.Join(filtered, " | ")
				} else {
					journal = "(no recent journal lines)"
				}
			}

			execStart := props["ExecStart"]
			activeState := props["ActiveState"]
			if activeState == "" {
				activeState = state
			}
			subState := props["SubState"]
			result := props["Result"]
			exitStatus := props["ExecMainStatus"]
			nRestarts := props["NRestarts"]

			exitName := exitStatusName(exitStatus)
			statusDetail := exitStatus
			if exitName != "" {
				statusDetail = fmt.Sprintf("%s (%s)", exitStatus, exitName)
			}

			detail := fmt.Sprintf(
				"systemd user service: %s; ExecStart=%s; ActiveState=%s; SubState=%s; Result=%s; exit=%s; NRestarts=%s; journal(last 5): %s",
				state, execStart, activeState, subState, result, statusDetail, nRestarts, journal,
			)
			hint := "Run `gitts install` to reinstall the service with the current binary path, then `systemctl --user restart gitts.service`."
			if exitStatus == "203" {
				hint = "ExecStart binary is missing or not executable (203/EXEC). Run `gitts install` to reinstall the service with the current binary path, then `systemctl --user restart gitts.service`."
			}
			return doctorCheck{Name: "service", Status: "warn", Detail: detail, Hint: hint}
		}
	}
	home, _ := homeDir()
	p := filepath.Join(home, ".config", "autostart", "gitts.desktop")
	if _, err := os.Stat(p); err == nil {
		return doctorCheck{Name: "service", Status: "pass", Detail: "autostart entry present: " + p}
	}
	return doctorCheck{Name: "service", Status: "warn", Detail: "no systemd user service or autostart entry detected", Hint: "Run `gitts install` (or add autostart/exec-once manually)."}
}

func parseShowProps(s string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[k] = v
	}
	return out
}

func exitStatusName(code string) string {
	switch strings.TrimSpace(code) {
	case "203":
		return "EXEC: ExecStart binary is missing or not executable"
	default:
		return ""
	}
}

func checkStore(ctx context.Context, dbPath string) []doctorCheck {
	st, err := store.Open(dbPath)
	if err != nil {
		return []doctorCheck{{Name: "store", Status: "fail", Detail: fmt.Sprintf("open store: %v", err), Hint: "Check store.path permissions."}}
	}
	defer func() { _ = st.Close() }()
	fi, err := os.Stat(dbPath)
	size := int64(0)
	if err == nil {
		size = fi.Size()
	}
	total, _ := st.Count(ctx, store.Filter{})
	unread, _ := st.Count(ctx, store.Filter{UnreadOnly: true})
	return []doctorCheck{{Name: "store", Status: "pass", Detail: fmt.Sprintf("path=%s size=%dB items=%d unread=%d", dbPath, size, total, unread)}}
}

func checkPath() doctorCheck {
	return checkPathWith(exec.LookPath, os.Executable)
}

func checkPathWith(lookPath func(string) (string, error), executable func() (string, error)) doctorCheck {
	p, err := lookPath("gitts")
	if err == nil {
		return doctorCheck{Name: "path", Status: "pass", Detail: "gitts resolves on PATH: " + p}
	}
	dir := "~/.local/bin"
	if exe, err := executable(); err == nil && exe != "" {
		dir = filepath.Dir(exe)
	}
	return doctorCheck{
		Name:   "path",
		Status: "warn",
		Detail: "gitts not found on $PATH",
		Hint:   fmt.Sprintf("bash/zsh: export PATH=%q:$PATH (add to ~/.bashrc or ~/.zshrc); fish: fish_add_path %s", dir, dir),
	}
}

func checkOldBash() doctorCheck {
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, ".local", "bin", "gitts")
	b, err := os.ReadFile(p)
	if err != nil {
		return doctorCheck{Name: "old_bash_script", Status: "pass", Detail: "no old ~/.local/bin/gitts bash script detected"}
	}
	lower := strings.ToLower(string(b))
	if strings.HasPrefix(string(b), "#!/bin/bash") || strings.Contains(lower, "github notifications") {
		return doctorCheck{Name: "old_bash_script", Status: "warn", Detail: "old Bash gitts script detected at " + p, Hint: "Run `gitts install` to back it up and replace with the Go binary."}
	}
	return doctorCheck{Name: "old_bash_script", Status: "pass", Detail: "no old Bash gitts script signature at " + p}
}
