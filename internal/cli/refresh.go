package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/ipc"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/poller"
	"github.com/atif-1402/gitts/internal/store"
)

// newRefreshCmd builds `gitts refresh`: ask a running daemon to poll now, or
// fetch once ourselves when there is no daemon (section 8).
func newRefreshCmd(app *App) *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "refresh",
		Short: "Fetch notifications from GitHub now",
		Long: `Ask the running gitts daemon to poll right now. If no daemon is
running, gitts does a one-shot fetch itself and stores the result.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()

			// A running daemon owns the poll loop and the D-Bus connection.
			// Poking it means one poll, one set of notifications, one source
			// of truth.
			if resp, ok := pokeDaemon(ctx); ok {
				return reportDaemonRefresh(app, resp)
			}

			// No daemon: do the fetch ourselves.
			cfg := app.loadConfig()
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

			p := poller.New(client, s, app.Log)
			res, err := p.Poll(ctx)
			if err != nil {
				return &exitError{code: ExitError, msg: err.Error()}
			}
			// Also poll watched sources (M3) best effort.
			if gql, err := ghapi.NewGraphQLClient(ghapi.Options{Host: cfg.GitHub.Host, Log: app.Log}); err == nil {
				for _, sp := range []*poller.SourcePoller{
					poller.NewSourcePoller(model.SourceReviewRequest, poller.SourceFunc(gql.ReviewRequests), s, app.Log).WithRefetch(gql.FetchPR),
					poller.NewSourcePoller(model.SourceMyPR, poller.SourceFunc(gql.MyPRs), s, app.Log).WithRefetch(gql.FetchPR),
					poller.NewSourcePoller(model.SourceMyIssue, poller.SourceFunc(gql.MyIssues), s, app.Log).WithRefetch(gql.FetchIssue),
					poller.NewSourcePoller(model.SourceMyDiscussion, poller.SourceFunc(gql.MyDiscussions), s, app.Log).WithRefetch(gql.FetchDiscussion),
				} {
					_, _ = sp.Poll(ctx)
				}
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
	style := app.iconStyle(false)
	switch {
	case res.NotModified:
		_, _ = fmt.Fprintln(w, "no changes")
	case res.FirstFetch:
		_, _ = fmt.Fprintf(w, "fetched %d notifications (first fetch: showing them, not notifying)\n", res.Fetched)
	default:
		_, _ = fmt.Fprintf(w, "fetched %d, %d new\n", res.Fetched, len(res.New))
		for _, it := range res.New {
			_, _ = fmt.Fprintf(w, "  %s%s\n", style.GlyphItem(it), describe(it))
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

// pokeDaemon asks a running daemon to refresh. ok is false when there is no
// daemon to ask; the caller falls back to a direct fetch.
func pokeDaemon(ctx context.Context) (*ipc.Response, bool) {
	path := config.SocketPath()
	if !ipc.Available(path) {
		return nil, false
	}
	resp, err := ipc.Call(ctx, path, ipc.Request{Op: ipc.OpRefresh})
	if err != nil {
		return nil, false
	}
	return resp, true
}

func reportDaemonRefresh(app *App, resp *ipc.Response) error {
	if !resp.OK {
		return &exitError{code: ExitError, msg: resp.Error}
	}
	if app.JSON {
		return printJSON(app.Out, resp.Data)
	}
	data := resp.Data
	if data == nil {
		data = map[string]any{}
	}
	// The daemon reports the same numbers the one-shot path does.
	switch {
	case boolVal(data["not_modified"]):
		_, _ = fmt.Fprintln(app.Out, "no changes")
	case boolVal(data["first_fetch"]):
		_, _ = fmt.Fprintf(app.Out, "fetched %v notifications (first fetch: showing them, not notifying)\n", data["fetched"])
	default:
		_, _ = fmt.Fprintf(app.Out, "fetched %v, %v new\n", data["fetched"], data["new"])
	}
	_, _ = fmt.Fprintf(app.Out, "stored %v (%v unread) (via daemon)\n", data["total"], data["unread"])
	return nil
}

func boolVal(v any) bool {
	b, _ := v.(bool)
	return b
}
