package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/actions"
	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/store"
)

func (app *App) addActionCmds(root *cobra.Command) {
	root.AddCommand(app.newOpenCmd(), app.newReadCmd(), app.newDoneCmd(), app.newUnsubscribeCmd(), app.newSnoozeCmd(), app.newWatchCmd(), newCompletionCmd(root))
}

func (app *App) loadStoreAndConfig() (*config.Config, *store.Store, error) {
	cfg, err := config.Load(app.ConfigPath)
	if err != nil {
		return nil, nil, err
	}
	storePath := config.StorePath()
	if p := os.Getenv("GITTS_DB"); p != "" {
		storePath = p
	}
	st, err := store.Open(storePath)
	if err != nil {
		return nil, nil, err
	}
	return cfg, st, nil
}

func resolveItem(ctx context.Context, st *store.Store, arg string) (storeItemKey string, err error) {
	// If numeric, treat as 1-based index in newest-first list.
	if n, err := strconv.Atoi(arg); err == nil && n > 0 {
		items, err := st.ListItems(ctx, store.Filter{Limit: n})
		if err != nil {
			return "", err
		}
		if len(items) < n {
			return "", fmt.Errorf("no item at index %d", n)
		}
		return items[n-1].Key, nil
	}
	return arg, nil
}

func (app *App) newOpenCmd() *cobra.Command {
	return &cobra.Command{Use: "open <id|index|key>", Short: "Open a notification in browser", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, st, err := app.loadStoreAndConfig()
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		ctx := cmd.Context()
		key, err := resolveItem(ctx, st, args[0])
		if err != nil {
			return err
		}
		it, err := st.GetItem(ctx, key)
		if err != nil {
			return err
		}
		ah := &actions.Handler{Open: actions.NewBrowser(cfg.Open.Command), Store: st, OpenMarksRead: cfg.Notify.OpenMarksRead}
		// For inbox thread items, mark read via GitHub if possible.
		if it.ThreadID != "" && cfg.Notify.OpenMarksRead {
			if gh, err := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host}); err == nil {
				ah.API = gh
			}
		}
		return ah.OpenItem(ctx, it)
	}}
}

func (app *App) newReadCmd() *cobra.Command {
	var all bool
	var yes bool
	cmd := &cobra.Command{Use: "read <id|index|key>", Short: "Mark a notification read", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, st, err := app.loadStoreAndConfig()
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		ctx := cmd.Context()
		if all {
			if !yes {
				_, _ = fmt.Fprint(cmd.OutOrStdout(), "Mark all unread notifications as read? [y/N]: ")
				line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				line = strings.TrimSpace(strings.ToLower(line))
				if line != "y" && line != "yes" {
					return fmt.Errorf("aborted")
				}
			}
			items, err := st.ListItems(ctx, store.Filter{UnreadOnly: true, Limit: 1000})
			if err != nil {
				return err
			}
			gh, _ := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host})
			n := 0
			for _, it := range items {
				ah := &actions.Handler{Store: st, API: gh}
				if err := ah.MarkRead(ctx, it); err == nil {
					n++
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "marked %d read\n", n)
			return nil
		}
		if len(args) != 1 {
			return &usageError{fmt.Errorf("missing id/key (or use --all)")}
		}
		key, err := resolveItem(ctx, st, args[0])
		if err != nil {
			return err
		}
		it, err := st.GetItem(ctx, key)
		if err != nil {
			return err
		}
		gh, _ := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host})
		ah := &actions.Handler{Store: st, API: gh}
		return ah.MarkRead(ctx, it)
	}}
	cmd.Flags().BoolVar(&all, "all", false, "mark all unread notifications read")
	cmd.Flags().BoolVar(&yes, "yes", false, "skip confirmation for --all")
	return cmd
}

func (app *App) newDoneCmd() *cobra.Command {
	return &cobra.Command{Use: "done <id|index|key>", Short: "Mark a notification done", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, st, err := app.loadStoreAndConfig()
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		ctx := cmd.Context()
		key, err := resolveItem(ctx, st, args[0])
		if err != nil {
			return err
		}
		it, err := st.GetItem(ctx, key)
		if err != nil {
			return err
		}
		gh, _ := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host})
		ah := &actions.Handler{Store: st, API: gh}
		return ah.MarkDone(ctx, it)
	}}
}

func (app *App) newUnsubscribeCmd() *cobra.Command {
	return &cobra.Command{Use: "unsubscribe <id|index|key>", Short: "Unsubscribe from a thread", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		cfg, st, err := app.loadStoreAndConfig()
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		ctx := cmd.Context()
		key, err := resolveItem(ctx, st, args[0])
		if err != nil {
			return err
		}
		it, err := st.GetItem(ctx, key)
		if err != nil {
			return err
		}
		gh, _ := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host})
		ah := &actions.Handler{Store: st, API: gh}
		return ah.Unsubscribe(ctx, it)
	}}
}

func (app *App) newSnoozeCmd() *cobra.Command {
	return &cobra.Command{Use: "snooze <id|index|key> <duration>", Short: "Snooze a notification (e.g. 30m, 2h)", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		_, st, err := app.loadStoreAndConfig()
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		ctx := cmd.Context()
		key, err := resolveItem(ctx, st, args[0])
		if err != nil {
			return err
		}
		d, err := time.ParseDuration(args[1])
		if err != nil {
			return &usageError{fmt.Errorf("invalid duration %q: %w", args[1], err)}
		}
		if d <= 0 {
			return &usageError{fmt.Errorf("duration must be > 0")}
		}
		until := time.Now().UTC().Add(d)
		if err := st.Snooze(ctx, key, until); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "snoozed until %s\n", until.Format(time.RFC3339))
		return nil
	}}
}

func (app *App) newWatchCmd() *cobra.Command {
	var asJSON bool
	var interval time.Duration
	cmd := &cobra.Command{Use: "watch", Short: "Watch for notification changes", RunE: func(cmd *cobra.Command, _ []string) error {
		_, st, err := app.loadStoreAndConfig()
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		ctx := cmd.Context()
		lastUnread := -1
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			unread, err := st.Count(ctx, store.Filter{UnreadOnly: true})
			if err == nil && unread != lastUnread {
				if asJSON {
					b, _ := json.Marshal(map[string]any{"unread": unread, "time": time.Now().UTC().Format(time.RFC3339)})
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
				} else {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "unread=%d\n", unread)
				}
				lastUnread = unread
			}
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
			}
		}
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output JSON lines")
	cmd.Flags().DurationVar(&interval, "interval", 5*time.Second, "poll interval")
	return cmd
}

func newCompletionCmd(root *cobra.Command) *cobra.Command {
	return &cobra.Command{Use: "completion [bash|zsh|fish]", Short: "Generate shell completion", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		switch args[0] {
		case "bash":
			return root.GenBashCompletion(cmd.OutOrStdout())
		case "zsh":
			return root.GenZshCompletion(cmd.OutOrStdout())
		case "fish":
			return root.GenFishCompletion(cmd.OutOrStdout(), true)
		default:
			return &usageError{fmt.Errorf("unknown shell %q (want bash|zsh|fish)", args[0])}
		}
	}}
}
