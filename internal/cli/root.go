// Package cli implements the gitts command line (cobra): global flags, exit
// codes and the subcommands. It owns no global mutable state; everything a
// command needs hangs off the App created per process.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/icons"
	"github.com/atif-1402/gitts/internal/ipc"
	"github.com/atif-1402/gitts/internal/logx"
	"github.com/atif-1402/gitts/internal/store"
	"github.com/atif-1402/gitts/internal/tui"
)

// Exit codes (section 8 of the brief).
const (
	ExitOK       = 0
	ExitError    = 1
	ExitUsage    = 2
	ExitNotFound = 3
)

// App carries the global flags and shared services into the subcommands.
type App struct {
	JSON       bool
	NoColor    bool
	ConfigPath string
	Verbose    bool
	Log        *slog.Logger

	// Out and Err are where user-facing output goes; tests inject buffers.
	Out io.Writer
	Err io.Writer
}

// usageError marks a user mistake (unknown command, bad flag) and maps to
// exit code 2.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

// exitError lets a command pick its own exit code. A non-empty msg is printed
// to stderr by Execute; an empty one means the command already reported.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return fmt.Sprintf("exit status %d", e.code)
}

// Execute runs gitts with the given arguments and returns the process exit
// code. It writes to the real stdout/stderr; see ExecuteTo for tests.
func Execute(args []string) int {
	return ExecuteTo(args, os.Stdout, os.Stderr)
}

// ExecuteTo runs gitts with the given arguments, sending output to out and
// err, and returns the process exit code.
func ExecuteTo(args []string, out, errW io.Writer) int {
	app := &App{Out: out, Err: errW}
	root := NewRootCmd(app)
	root.SetOut(out)
	root.SetErr(errW)
	root.SetArgs(args)

	if err := root.ExecuteContext(context.Background()); err != nil {
		var ue *usageError
		if errors.As(err, &ue) {
			_, _ = fmt.Fprintf(errW, "gitts: %v\n", ue.err)
			_, _ = fmt.Fprintln(errW, "Run 'gitts --help' for usage.")
			return ExitUsage
		}
		var ee *exitError
		if errors.As(err, &ee) {
			if ee.msg != "" {
				_, _ = fmt.Fprintf(errW, "gitts: %v\n", ee.msg)
			}
			return ee.code
		}
		_, _ = fmt.Fprintf(errW, "gitts: %v\n", err)
		return ExitError
	}
	return ExitOK
}

// NewRootCmd builds the gitts command tree around app.
func NewRootCmd(app *App) *cobra.Command {
	root := &cobra.Command{
		Use:   "gitts",
		Short: "Fast, good-looking GitHub notifications",
		Long: `gitts polls GitHub and shows you what needs attention: a desktop
notification daemon with clickable actions, a scriptable CLI, and a TUI
dashboard (run "gitts" with no arguments on a terminal).`,
		SilenceUsage:  true,
		SilenceErrors: true,
		// Anything that is not a known subcommand is a mistake: report it
		// as a usage error (exit 2) instead of running the root command.
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return nil
			}
			return &usageError{fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())}
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return runRoot(app)
		},
	}

	pf := root.PersistentFlags()
	pf.BoolVar(&app.JSON, "json", false, "emit JSON where the command supports it")
	pf.BoolVar(&app.NoColor, "no-color", false, "disable coloured output (also honours NO_COLOR)")
	pf.StringVar(&app.ConfigPath, "config", "", "config file (default "+config.File()+")")
	pf.BoolVarP(&app.Verbose, "verbose", "v", false, "debug logging on stderr")

	// Bad flags are usage errors too.
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &usageError{err}
	})

	root.PersistentPreRunE = func(_ *cobra.Command, _ []string) error {
		app.Log = logx.New(app.Verbose)
		return nil
	}

	root.AddCommand(
		newVersionCmd(app),
		newConfigCmd(app),
		newListCmd(app),
		newCountCmd(app),
		newRefreshCmd(app),
		newDaemonCmd(app),
		newTestCmd(app),
		app.newDoctorCmd(),
		app.newInstallCmd(),
		app.newUninstallCmd(),
		app.newStatusCmd(),
		app.newLogsCmd(),
		app.newTUICmd(),
	)
	app.addActionCmds(root)
	return root
}

// runRoot is `gitts` with no arguments. On a terminal it launches the TUI;
// otherwise it falls back to plain list output.
func runRoot(app *App) error {
	if !isTerminal(app.Out) {
		return runPlainList(app)
	}
	return runTUI(app)
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func runPlainList(app *App) error {
	// Reuse list command behavior without duplicating its logic.
	return newListCmd(app).RunE(nil, nil)
}

func runTUI(app *App) error {
	start := time.Now()
	dbPath := configuredStorePath(app)
	st, err := store.Open(dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	cfgPath := app.ConfigPath
	if cfgPath == "" {
		cfgPath = config.File()
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		cfg = config.Defaults()
	}
	style := icons.New(cfg.Icons.TUI, cfg.Icons.Padding, false)
	daemonAlive := ipc.Available(config.SocketPath())

	opts := tui.Options{
		Store:          st,
		IconStyle:      style,
		Now:            time.Now,
		Start:          start,
		Timing:         os.Getenv("GITTS_TUI_TIMING") == "1",
		TimingOut:      app.Err,
		NoColor:        app.NoColor || os.Getenv("NO_COLOR") != "",
		Login:          "",
		DaemonAlive:    daemonAlive,
		ThemeName:      cfg.TUI.Theme,
		Selection:      cfg.TUI.Selection,
		Density:        cfg.TUI.Density,
		DefaultTab:     cfg.TUI.DefaultTab,
		ColorOverrides: cfg.TUI.Colors,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	m := tui.New(opts)
	p := tea.NewProgram(m, tea.WithContext(ctx))

	var finalModel tea.Model
	var runErr error
	func() {
		defer func() {
			if r := recover(); r != nil {
				// Bubble Tea restores terminal on normal paths; on panic we still
				// want the panic visible on stderr after restore.
				_, _ = fmt.Fprintf(app.Err, "gitts tui panic: %v\n", r)
				panic(r)
			}
		}()
		finalModel, runErr = p.Run()
	}()
	if fm, ok := finalModel.(tui.Model); ok && opts.Timing {
		_, _ = fmt.Fprintf(app.Err, "gitts tui: first_paint=%s\n", fm.FirstPaint())
	}
	return runErr
}

// configPath resolves the config file for this invocation: --config, then
// $GITTS_CONFIG, then the XDG default.
func (a *App) configPath() string {
	if a.ConfigPath != "" {
		return a.ConfigPath
	}
	if p := os.Getenv("GITTS_CONFIG"); p != "" {
		return p
	}
	return config.File()
}

// printJSON writes v as indented JSON with a trailing newline.
func printJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode json: %w", err)
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}
