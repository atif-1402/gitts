package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/poller"
	"github.com/atif-1402/gitts/internal/store"
)

// newRefreshCmd builds `gitts refresh`: fetch now and report what changed.
// With a daemon running it will eventually ask the daemon (M2); for now it
// does the fetch itself, which is also what the daemon's first poll does.
func newRefreshCmd(app *App) *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "refresh",
		Short: "Fetch notifications from GitHub once, then show what changed",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := config.Load(app.configPath())
			if err != nil {
				// A missing or broken config must not stop a refresh: the
				// defaults are always valid (section 6).
				app.Log.Warn("config not usable, using defaults", "err", err)
				cfg = config.Defaults()
			}

			client, err := ghapi.New(ghapi.Options{
				Host: cfg.GitHub.Host,
				Log:  app.Log,
			})
			if err != nil {
				return &exitError{code: ExitError, msg: err.Error()}
			}

			s, err := store.Open(configuredStorePath(app))
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()

			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()

			p := poller.New(client, s, app.Log)
			res, err := p.Poll(ctx)
			if err != nil {
				return &exitError{code: ExitError, msg: err.Error()}
			}

			return reportRefresh(app, s, res)
		},
	}
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "give up after this long")
	return cmd
}

// reportRefresh prints or encodes the outcome of one poll.
func reportRefresh(app *App, s *store.Store, res *poller.Result) error {
	total, err := s.Count(context.Background(), store.Filter{})
	if err != nil {
		return err
	}
	unread, err := s.Count(context.Background(), store.Filter{UnreadOnly: true})
	if err != nil {
		return err
	}

	if app.JSON {
		// New items are echoed so a script can act on them without a second
		// query; an empty slice still encodes as [].
		fresh := make([]model.Item, 0, len(res.New))
		fresh = append(fresh, res.New...)
		return printJSON(app.Out, map[string]any{
			"fetched":     res.Fetched,
			"new":         len(res.New),
			"items":       fresh,
			"total":       total,
			"unread":      unread,
			"unchanged":   res.NotModified,
			"first_fetch": res.FirstFetch,
			"poll_after":  res.Interval.String(),
		})
	}

	w := app.Out
	switch {
	case res.NotModified:
		_, _ = fmt.Fprintln(w, "no changes")
	case res.FirstFetch:
		_, _ = fmt.Fprintf(w, "fetched %d notifications (first fetch: showing them, not notifying)\n", res.Fetched)
	default:
		_, _ = fmt.Fprintf(w, "fetched %d, %d new\n", res.Fetched, len(res.New))
		for _, it := range res.New {
			_, _ = fmt.Fprintf(w, "  %s %s\n", string(model.NerdGlyphItem(it)), describe(it))
		}
	}
	_, err = fmt.Fprintf(w, "stored %d (%d unread)\n", total, unread)
	return err
}

// describe renders one item as "repo#number title".
func describe(it model.Item) string {
	if it.Number > 0 {
		return fmt.Sprintf("%s#%d %s", it.Repo, it.Number, it.Title)
	}
	return fmt.Sprintf("%s %s", it.Repo, it.Title)
}
