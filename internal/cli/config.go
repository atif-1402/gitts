package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/config"
)

// newConfigCmd builds `gitts config init|path|check|edit`.
func newConfigCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage the gitts configuration",
	}
	cmd.AddCommand(
		newConfigInitCmd(app),
		newConfigPathCmd(app),
		newConfigCheckCmd(app),
		newConfigEditCmd(app),
	)
	return cmd
}

// newConfigInitCmd builds `gitts config init`.
func newConfigInitCmd(app *App) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a fully commented default config file",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path := app.configPath()
			if err := config.Init(path, force); err != nil {
				return err
			}
			if app.JSON {
				return printJSON(app.Out, map[string]any{"path": path, "written": true})
			}
			_, err := fmt.Fprintf(app.Out, "wrote %s\n", path)
			return err
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config file")
	return cmd
}

// newConfigPathCmd builds `gitts config path`.
func newConfigPathCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "Print the config file path gitts would read",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path := app.configPath()
			if app.JSON {
				return printJSON(app.Out, map[string]any{"path": path, "exists": exists(path)})
			}
			_, err := fmt.Fprintln(app.Out, path)
			return err
		},
	}
}

// newConfigCheckCmd builds `gitts config check`.
func newConfigCheckCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Validate the config file and report problems with line numbers",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path := app.configPath()
			issues, err := config.Check(path)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					// No file is fine: the defaults are valid.
					if app.JSON {
						return printJSON(app.Out, map[string]any{
							"path": path, "exists": false, "valid": true, "issues": []config.Issue{},
						})
					}
					_, _ = fmt.Fprintf(app.Out, "no config file at %s; using defaults\n", path)
					return nil
				}
				return fmt.Errorf("check %s: %w", path, err)
			}

			if len(issues) == 0 {
				if app.JSON {
					return printJSON(app.Out, map[string]any{
						"path": path, "exists": true, "valid": true, "issues": []config.Issue{},
					})
				}
				_, err := fmt.Fprintf(app.Out, "config OK: %s\n", path)
				return err
			}

			if app.JSON {
				if err := printJSON(app.Out, map[string]any{
					"path": path, "exists": true, "valid": false, "issues": issues,
				}); err != nil {
					return err
				}
			} else {
				for _, is := range issues {
					switch {
					case is.Line > 0 && is.Column > 0:
						_, _ = fmt.Fprintf(app.Out, "%s:%d:%d: %s\n", path, is.Line, is.Column, is.Message)
					case is.Line > 0:
						_, _ = fmt.Fprintf(app.Out, "%s:%d: %s\n", path, is.Line, is.Message)
					default:
						_, _ = fmt.Fprintf(app.Out, "%s: %s\n", path, is.Message)
					}
				}
			}
			// Problems are already reported; exit 1 without repeating them.
			return &exitError{code: ExitError}
		},
	}
}

// newConfigEditCmd builds `gitts config edit`.
func newConfigEditCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "edit",
		Short: "Open the config file in $EDITOR",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path := app.configPath()
			editor := strings.Fields(os.Getenv("EDITOR"))
			if len(editor) == 0 {
				return &exitError{code: ExitError, msg: "$EDITOR is not set"}
			}
			if !exists(path) {
				// Editing a file that does not exist yet: start from the
				// commented default so the user has something to work with.
				if err := config.Init(path, false); err != nil {
					return err
				}
			}
			// argv slice only: never build a shell command line.
			c := exec.Command(editor[0], append(editor[1:], path)...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, app.Out, app.Err
			if err := c.Run(); err != nil {
				return fmt.Errorf("editor %q: %w", editor[0], err)
			}
			return nil
		},
	}
}

// exists reports whether path is an existing file.
func exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
