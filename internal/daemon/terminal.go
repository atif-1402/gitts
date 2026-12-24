package daemon

import (
	"os/exec"
	"strings"
)

// TerminalCommand resolves how to launch "gitts" in a terminal for the
// summary-card "Open gitts" action.
// Order: configured command, $TERMINAL, xdg-terminal-exec, common terminals.
// ok=false means no terminal was found (caller should open web inbox).
func TerminalCommand(configured string, terminalEnv string, lookPath func(string) (string, error)) (name string, args []string, ok bool) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if cmd := strings.TrimSpace(configured); cmd != "" {
		fields := strings.Fields(cmd)
		if len(fields) > 0 {
			return fields[0], fields[1:], true
		}
	}
	if t := strings.TrimSpace(terminalEnv); t != "" {
		return t, []string{"-e", "gitts"}, true
	}
	for _, c := range [][]string{{"xdg-terminal-exec", "gitts"}, {"kitty", "--", "gitts"}, {"alacritty", "-e", "gitts"}, {"foot", "gitts"}, {"wezterm", "start", "--", "gitts"}, {"gnome-terminal", "--", "gitts"}, {"konsole", "-e", "gitts"}, {"xterm", "-e", "gitts"}} {
		if _, err := lookPath(c[0]); err == nil {
			return c[0], c[1:], true
		}
	}
	return "", nil, false
}
