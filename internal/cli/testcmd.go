package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/actions"
	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/notify"
	"github.com/atif-1402/gitts/internal/store"
)

func newTestCmd(app *App) *cobra.Command {
	var (
		kind    string
		timeout time.Duration
		noSound bool
	)
	cmd := &cobra.Command{
		Use:   "test [--kind pr|issue|discussion|release|ci|burst]",
		Short: "Send a sample notification end-to-end (sound, icon, actions)",
		Long: `Fire a sample desktop notification through the same path the daemon
uses: D-Bus notify, the hashed icon, the chime, and action routing.

The command stays running so the Open / Mark read buttons can be received.
Press Ctrl-C to stop. Re-run after changing [sound] volume or icons.mode in
the config to hear/see the difference (config is read fresh each run).`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg := app.loadConfig()

			// Apply --no-sound as a local override (does not touch config).
			if noSound {
				cfg.Sound.Enabled = false
			}

			dbusClient, err := notify.Connect(app.Log)
			if err != nil {
				return &exitError{code: ExitError, msg: fmt.Sprintf("notification server unavailable: %v", err)}
			}
			defer func() { _ = dbusClient.Close() }()

			sound := &notify.Sound{Log: app.Log}
			n := notify.NewNotifier(dbusClient, sound, config.StateDir(), app.Log)

			items := sampleItems(kind)
			if kind == "burst" {
				// Force the summary path regardless of max_individual.
				cfg.Notify.MaxIndividual = 0
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			// Open a store if available so mark-read/done can update it; a
			// missing store is fine for a visual test.
			var st *store.Store
			if s, err := store.Open(configuredStorePath(app)); err == nil {
				st = s
				defer func() { _ = s.Close() }()
			} else {
				app.Log.Warn("store unavailable (mark read will be API/local-only)", "err", err)
			}

			// Optional GitHub client: only useful if the sample has a real
			// thread id. Our samples don't, so this stays nil unless a token
			// exists and we want to prove wiring.
			var api *ghapi.Client
			if gh, err := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host, Log: app.Log}); err == nil {
				api = gh
			}

			ah := &actions.Handler{
				API:           api,
				Store:         st,
				Open:          actions.NewBrowser(cfg.Open.Command),
				Log:           app.Log,
				OpenMarksRead: cfg.Notify.OpenMarksRead,
				Cache:         ghapi.NewURLCache(10 * time.Minute),
			}

			done := make(chan string, 1)
			dbusClient.OnEvent(func(ev notify.Event) {
				if ev.Action == "" {
					select {
					case done <- "closed":
					default:
					}
					return
				}
				app.Log.Info("action received", "action", ev.Action, "key", ev.Key, "id", ev.ID)
				handleTestAction(ctx, app, ah, cfg, ev, items)
				select {
				case done <- ev.Action:
				default:
				}
			})

			_, err = n.Notify(ctx, *cfg, items)
			if err != nil {
				return &exitError{code: ExitError, msg: err.Error()}
			}

			_, _ = fmt.Fprintf(app.Out, "sent %d sample notification(s) (kind=%s)\n", len(items), kind)
			_, _ = fmt.Fprintf(app.Out, "sound: enabled=%v volume=%d file=%q command=%q respect_dnd=%v\n",
				cfg.Sound.Enabled, cfg.Sound.Volume, cfg.Sound.File, cfg.Sound.Command, cfg.Sound.RespectDND)
			_, _ = fmt.Fprintf(app.Out, "icon:  mode=%s file=%q\n", cfg.Icons.Mode, cfg.Icons.File)
			_, _ = fmt.Fprintln(app.Out, "waiting for an action (Open / Mark read / click)... Ctrl-C to stop")
			_, _ = fmt.Fprintln(app.Out, "tip: change [sound] volume in the config and re-run gitts test to hear the difference")

			timer := time.NewTimer(timeout)
			defer timer.Stop()
			select {
			case what := <-done:
				_, _ = fmt.Fprintf(app.Out, "received: %s\n", what)
				// Give the action handler a moment to finish (open/mark-read).
				time.Sleep(500 * time.Millisecond)
				return nil
			case <-timer.C:
				_, _ = fmt.Fprintln(app.Out, "timed out waiting for an action (the notification may still be on screen)")
				return nil
			case <-ctx.Done():
				_, _ = fmt.Fprintln(app.Out, "stopped")
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "issue", "sample kind: pr, issue, discussion, release, ci, burst")
	cmd.Flags().DurationVar(&timeout, "timeout", 90*time.Second, "how long to wait for an action")
	cmd.Flags().BoolVar(&noSound, "no-sound", false, "skip the chime for this run")
	return cmd
}

func handleTestAction(ctx context.Context, app *App, ah *actions.Handler, cfg *config.Config, ev notify.Event, items []model.Item) {
	// Summary card.
	if ev.Key == "__summary__" {
		switch ev.Action {
		case notify.ActionDefault, notify.ActionOpen:
			_, _ = fmt.Fprintln(app.Out, "action: Open gitts (sample) — no terminal_command launched by this test")
			return
		case notify.ActionOpenInbox:
			b := actions.NewBrowser(cfg.Open.Command)
			u := "https://" + cfg.GitHub.Host + "/notifications"
			if err := b.Open(ctx, u); err != nil {
				_, _ = fmt.Fprintf(app.Err, "open inbox: %v\n", err)
			} else {
				_, _ = fmt.Fprintf(app.Out, "opened %s\n", u)
			}
			return
		}
	}

	// Find the sample item.
	var item model.Item
	found := false
	for _, it := range items {
		if it.Key == ev.Key {
			item = it
			found = true
			break
		}
	}
	if !found {
		_, _ = fmt.Fprintf(app.Err, "action for unknown key %q\n", ev.Key)
		return
	}

	switch ev.Action {
	case notify.ActionDefault, notify.ActionOpen:
		if err := ah.OpenItem(ctx, item); err != nil {
			_, _ = fmt.Fprintf(app.Err, "open/mark-read: %v\n", err)
		} else {
			_, _ = fmt.Fprintf(app.Out, "opened %s\n", item.WebURL)
			if cfg.Notify.OpenMarksRead {
				_, _ = fmt.Fprintln(app.Out, "mark-read: sample item has no thread_id, so no PATCH call was made (real notifications will PATCH /notifications/threads/{id})")
			}
		}
	case notify.ActionRead:
		if item.ThreadID == "" {
			_, _ = fmt.Fprintln(app.Out, "mark-read: sample item has no thread_id, so no PATCH call was made (real notifications will PATCH /notifications/threads/{id})")
			return
		}
		if err := ah.MarkRead(ctx, item); err != nil {
			_, _ = fmt.Fprintf(app.Err, "mark read: %v\n", err)
		} else {
			_, _ = fmt.Fprintln(app.Out, "marked read")
		}
	case notify.ActionDone:
		if err := ah.MarkDone(ctx, item); err != nil {
			_, _ = fmt.Fprintf(app.Err, "mark done: %v\n", err)
		} else {
			_, _ = fmt.Fprintln(app.Out, "marked done (local)")
		}
	}
}

func sampleItems(kind string) []model.Item {
	now := time.Now().UTC()
	base := func(k model.Kind, repo string, n int, title, reason, url string) model.Item {
		return model.Item{
			Key:       fmt.Sprintf("test:%s:%d", repo, n),
			Source:    model.SourceInbox,
			ThreadID:  "", // sample: no real thread to PATCH
			Kind:      k,
			Repo:      repo,
			Number:    n,
			Title:     title,
			Reason:    reason,
			State:     "open",
			Actor:     "octocat",
			WebURL:    url,
			UpdatedAt: now,
			Unread:    true,
		}
	}

	switch strings.ToLower(kind) {
	case "pr", "pull_request":
		return []model.Item{base(model.KindPullRequest, "atif-1402/gitts", 42, "Add notification daemon", "review_requested", "https://github.com/atif-1402/gitts/pull/42")}
	case "discussion":
		return []model.Item{base(model.KindDiscussion, "example/project", 9001, "How should notification spacing work?", "mention", "https://github.com/example/project/discussions/9001")}
	case "release":
		return []model.Item{base(model.KindRelease, "cli/cli", 0, "v2.99.0", "subscribed", "https://github.com/cli/cli/releases/latest")}
	case "ci":
		it := base(model.KindPullRequest, "atif-1402/gitts", 42, "Add notification daemon", "ci_activity", "https://github.com/atif-1402/gitts/pull/42")
		it.State = "open"
		return []model.Item{it}
	case "burst":
		return []model.Item{
			base(model.KindIssue, "atif-1402/gitts", 1, "Glyph overlaps repo name", "mention", "https://github.com/atif-1402/gitts/issues/1"),
			base(model.KindPullRequest, "atif-1402/gitts", 2, "Fix icon padding", "review_requested", "https://github.com/atif-1402/gitts/pull/2"),
			base(model.KindDiscussion, "example/project", 3, "Waybar glyph spacing", "mention", "https://github.com/example/project/discussions/3"),
			base(model.KindRelease, "cli/cli", 0, "v2.99.0", "subscribed", "https://github.com/cli/cli/releases/latest"),
			base(model.KindIssue, "golang/go", 99, "net/http: something", "subscribed", "https://github.com/golang/go/issues/99"),
		}
	default: // issue
		return []model.Item{base(model.KindIssue, "atif-1402/gitts", 1, "Glyph overlaps repo name", "mention", "https://github.com/atif-1402/gitts/issues/1")}
	}
}
