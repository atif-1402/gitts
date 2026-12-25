package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

func (app *App) newInstallCmd() *cobra.Command {
	var method string
	var noStart bool
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install gitts as a user service/autostart entry",
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			m := method
			if m == "" || m == "auto" {
				if _, err := exec.LookPath("systemctl"); err == nil {
					m = "systemd"
				} else {
					m = "autostart"
				}
			}
			switch m {
			case "systemd":
				if err := installSystemd(cmd, home, exe, !noStart); err != nil {
					return err
				}
			case "autostart":
				if err := installAutostart(cmd, home, exe); err != nil {
					return err
				}
			default:
				return &usageError{fmt.Errorf("unknown --method %q (want systemd|autostart|auto)", method)}
			}
			warnPATH(cmd.OutOrStdout(), filepath.Dir(exe), os.Getenv)
			return nil
		},
	}
	cmd.Flags().StringVar(&method, "method", "auto", "install method: systemd|autostart|auto")
	cmd.Flags().BoolVar(&noStart, "no-start", false, "do not start the service now")
	return cmd
}

func installSystemd(cmd *cobra.Command, home, exe string, start bool) error {
	if err := migrateOldBashScript(home, exe); err != nil {
		return err
	}
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		return err
	}
	unitPath := filepath.Join(unitDir, "gitts.service")
	unit := fmt.Sprintf(`[Unit]
Description=GitHub notifications daemon (gitts)
After=graphical-session.target
PartOf=graphical-session.target

[Service]
Type=notify
ExecStart=%s daemon
Restart=on-failure
RestartSec=5
WatchdogSec=60
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=graphical-session.target
`, exe)
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "systemctl not found; wrote unit:", unitPath)
		return nil
	}
	if out, err := exec.Command("systemctl", "--user", "daemon-reload").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %v: %s", err, string(out))
	}
	if out, err := exec.Command("systemctl", "--user", "enable", "gitts.service").CombinedOutput(); err != nil {
		return fmt.Errorf("systemctl enable: %v: %s", err, string(out))
	}
	if start {
		_ = exec.Command("systemctl", "--user", "stop", "gitts.service").Run()
		if out, err := exec.Command("systemctl", "--user", "start", "gitts.service").CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl start: %v: %s", err, string(out))
		}
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), "installed systemd user service:", unitPath)
	return nil
}

func installAutostart(cmd *cobra.Command, home, exe string) error {
	if err := migrateOldBashScript(home, exe); err != nil {
		return err
	}
	dir := filepath.Join(home, ".config", "autostart")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "gitts.desktop")
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=gitts
Comment=GitHub notifications daemon
Exec=%s daemon
X-GNOME-Autostart-enabled=true
`, exe)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), "installed autostart entry:", path)
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Hyprland/sway/i3 hint: exec-once = gitts daemon")
	return nil
}

func migrateOldBashScript(home, newExe string) error {
	old := filepath.Join(home, ".local", "bin", "gitts")
	b, err := os.ReadFile(old)
	if err != nil {
		return nil // nothing to migrate
	}
	lower := strings.ToLower(string(b))
	if !strings.HasPrefix(string(b), "#!/bin/bash") && !strings.Contains(lower, "github notifications") {
		return nil
	}
	backup := old + ".bash.bak"
	if err := os.WriteFile(backup, b, 0o755); err != nil {
		return fmt.Errorf("backup old bash script: %w", err)
	}
	// Replace with wrapper/symlink-like copy of current exe path: write a small shim.
	// We copy the binary if possible; otherwise write a shim.
	input, err := os.ReadFile(newExe)
	if err == nil {
		if err := os.WriteFile(old, input, 0o755); err != nil {
			return fmt.Errorf("replace old bash script: %w", err)
		}
	} else {
		shim := fmt.Sprintf("#!/bin/sh\nexec %q \"$@\"\n", newExe)
		if err := os.WriteFile(old, []byte(shim), 0o755); err != nil {
			return fmt.Errorf("replace old bash script: %w", err)
		}
	}
	return nil
}

func (app *App) newUninstallCmd() *cobra.Command {
	var method string
	cmd := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove gitts service/autostart entry",
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			if method == "" || method == "auto" || method == "systemd" {
				unitPath := filepath.Join(home, ".config", "systemd", "user", "gitts.service")
				if _, err := os.Stat(unitPath); err == nil {
					_ = exec.Command("systemctl", "--user", "disable", "--now", "gitts.service").Run()
					_ = os.Remove(unitPath)
					_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), "removed systemd user service:", unitPath)
				}
			}
			if method == "" || method == "auto" || method == "autostart" {
				p := filepath.Join(home, ".config", "autostart", "gitts.desktop")
				if _, err := os.Stat(p); err == nil {
					_ = os.Remove(p)
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), "removed autostart entry:", p)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&method, "method", "auto", "uninstall method: systemd|autostart|auto")
	return cmd
}

func (app *App) newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show gitts service status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := exec.LookPath("systemctl"); err == nil {
				out, _ := exec.Command("systemctl", "--user", "status", "gitts.service", "--no-pager").CombinedOutput()
				_, _ = cmd.OutOrStdout().Write(out)
				return nil
			}
			home, _ := os.UserHomeDir()
			p := filepath.Join(home, ".config", "autostart", "gitts.desktop")
			if _, err := os.Stat(p); err == nil {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "autostart entry present:", p)
				return nil
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no systemd service or autostart entry found")
			return nil
		},
	}
}

func (app *App) newLogsCmd() *cobra.Command {
	var follow bool
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show gitts logs (systemd journal)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := exec.LookPath("journalctl"); err != nil {
				return fmt.Errorf("journalctl not found; logs are only available for systemd installs")
			}
			args := []string{"--user", "-u", "gitts.service", "--no-pager", "-n", "200"}
			if follow {
				args = append(args, "-f")
			}
			c := exec.CommandContext(cmd.Context(), "journalctl", args...)
			c.Stdout = cmd.OutOrStdout()
			c.Stderr = cmd.ErrOrStderr()
			return c.Run()
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow logs")
	return cmd
}

func warnPATH(w io.Writer, dir string, getenv func(string) string) {
	if dir == "" || dir == "." || dirOnPATH(dir, getenv("PATH")) {
		return
	}
	_, _ = fmt.Fprintln(w, "warning: "+dir+" is not on $PATH; gitts may not be found in new shells")
	_, _ = fmt.Fprintf(w, "  bash/zsh: export PATH=%q:$PATH   (add to ~/.bashrc or ~/.zshrc)\n", dir)
	_, _ = fmt.Fprintf(w, "  fish:     fish_add_path %s\n", dir)
}

func dirOnPATH(dir string, pathEnv string) bool {
	dir = filepath.Clean(dir)
	for _, p := range filepath.SplitList(pathEnv) {
		if p == "" {
			continue
		}
		if filepath.Clean(p) == dir {
			return true
		}
	}
	return false
}
