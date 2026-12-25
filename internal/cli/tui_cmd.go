package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/icons"
	"github.com/atif-1402/gitts/internal/tui"
)

func (app *App) newTUICmd() *cobra.Command {
	var demo bool
	var dump bool
	var size string
	var theme string
	cmd := &cobra.Command{
		Use:    "tui",
		Short:  "Open the TUI dashboard",
		Hidden: false,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if demo {
				return runDemoTUI(app, dump, size, theme)
			}
			return runTUI(app)
		},
	}
	cmd.Flags().BoolVar(&demo, "demo", false, "load built-in fixture data (no real store/config/socket)")
	cmd.Flags().BoolVar(&dump, "dump", false, "render one frame to stdout and exit (requires --demo)")
	cmd.Flags().StringVar(&size, "size", "140x40", "terminal size for --dump as WxH")
	cmd.Flags().StringVar(&theme, "theme", "ansi", "theme name for --demo")
	_ = cmd.Flags().MarkHidden("demo")
	_ = cmd.Flags().MarkHidden("dump")
	_ = cmd.Flags().MarkHidden("size")
	_ = cmd.Flags().MarkHidden("theme")
	return cmd
}

func runDemoTUI(app *App, dump bool, size, themeName string) error {
	now := time.Date(2026, 1, 2, 15, 0, 0, 0, time.UTC)
	st := tui.DemoStore(now)
	w, h, err := parseSize(size)
	if err != nil {
		return err
	}
	opts := tui.Options{
		Store:         st,
		IconStyle:     icons.New(icons.ModeUnicode, 1, false),
		Now:           func() time.Time { return now },
		Start:         now.Add(-10 * time.Millisecond),
		NoColor:       app.NoColor || os.Getenv("NO_COLOR") != "",
		Login:         "demo",
		DaemonAlive:   true,
		NextPoll:      42 * time.Second,
		RateLimit:     "4821",
		ThemeName:     themeName,
		Selection:     "bar",
		Density:       "comfortable",
		DefaultTab:    "inbox",
		InitialWidth:  w,
		InitialHeight: h,
		Demo:          true,
	}
	m := tui.New(opts)
	m = tui.LoadSync(m)
	if dump {
		_, err := fmt.Fprintln(app.Out, m.View().Content)
		return err
	}
	p := tea.NewProgram(m)
	_, err = p.Run()
	return err
}

func parseSize(s string) (int, int, error) {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(s)), "x")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid --size %q (want WxH)", s)
	}
	w, err := strconv.Atoi(parts[0])
	if err != nil || w <= 0 {
		return 0, 0, fmt.Errorf("invalid --size %q (want WxH)", s)
	}
	h, err := strconv.Atoi(parts[1])
	if err != nil || h <= 0 {
		return 0, 0, fmt.Errorf("invalid --size %q (want WxH)", s)
	}
	return w, h, nil
}
