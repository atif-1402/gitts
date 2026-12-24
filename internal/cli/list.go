package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/icons"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

// newListCmd builds `gitts list`: instant, read from the store (section 8).
func newListCmd(app *App) *cobra.Command {
	var (
		allRead bool
		kinds   []string
		repo    string
		reasons []string
		source  string
		limit   int
		plain   bool
	)
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List notifications from the local store",
		Long: `List shows what gitts already fetched, so it is instant and works
offline. Run "gitts refresh" first if you want the very latest.`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			f, err := buildFilter(allRead, kinds, repo, reasons, source, limit)
			if err != nil {
				return err
			}
			s, err := store.Open(configuredStorePath(app))
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()

			items, err := s.ListItems(context.Background(), f)
			if err != nil {
				return err
			}
			if app.JSON {
				// An empty list must still encode as [], not null.
				if items == nil {
					items = []model.Item{}
				}
				return printJSON(app.Out, items)
			}
			return writePlain(app.Out, items, app.iconStyle(plain))
		},
	}

	f := cmd.Flags()
	f.Bool("unread", false, "only unread (the default; this is what list shows anyway)")
	f.BoolVar(&allRead, "all", false, "include read notifications")
	f.StringSliceVar(&kinds, "kind", nil, "comma-separated kinds: pr, issue, discussion, release, commit, ci, invite, security, other")
	f.StringVar(&repo, "repo", "", "only this owner/repo")
	f.StringSliceVar(&reasons, "reason", nil, "comma-separated reasons: mention, review_requested, assign, ...")
	f.StringVar(&source, "source", "", "only this source: inbox, prs, issues, discussions, reviews")
	f.IntVar(&limit, "limit", 0, "show at most N items (0 = no limit)")
	f.BoolVar(&plain, "plain", false, "plain output without glyphs or colour")
	return cmd
}

// newCountCmd builds `gitts count`: one number, for status bars (section 8).
func newCountCmd(app *App) *cobra.Command {
	var (
		unreadOnly bool
		kinds      []string
		repo       string
		reasons    []string
		source     string
	)
	cmd := &cobra.Command{
		Use:   "count",
		Short: "Print how many notifications match (a single number)",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			// count defaults to everything (the flag is --unread, not
			// --all), so status bars can show a total.
			f, err := buildFilter(!unreadOnly, kinds, repo, reasons, source, 0)
			if err != nil {
				return err
			}
			s, err := store.Open(configuredStorePath(app))
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()

			n, err := s.Count(context.Background(), f)
			if err != nil {
				return err
			}
			if app.JSON {
				return printJSON(app.Out, map[string]any{"count": n, "unread": unreadOnly})
			}
			_, err = fmt.Fprintf(app.Out, "%d\n", n)
			return err
		},
	}

	f := cmd.Flags()
	f.BoolVar(&unreadOnly, "unread", false, "count only unread")
	f.StringSliceVar(&kinds, "kind", nil, "comma-separated kinds")
	f.StringVar(&repo, "repo", "", "only this owner/repo")
	f.StringSliceVar(&reasons, "reason", nil, "comma-separated reasons")
	f.StringVar(&source, "source", "", "only this source")
	return cmd
}

// buildFilter turns flags into a store.Filter, mapping the short kind and
// source spellings from section 8 onto the model enums. The default is
// unread-only; --all widens it.
func buildFilter(all bool, kinds []string, repo string, reasons []string, source string, limit int) (store.Filter, error) {
	f := store.Filter{UnreadOnly: !all, Repo: repo, Reasons: reasons, Limit: limit}

	for _, k := range kinds {
		kind, err := parseKind(k)
		if err != nil {
			return store.Filter{}, err
		}
		f.Kinds = append(f.Kinds, kind)
	}
	if source != "" {
		src, err := parseSource(source)
		if err != nil {
			return store.Filter{}, err
		}
		f.Source = src
	}
	return f, nil
}

// parseKind maps the CLI spelling onto model.Kind.
func parseKind(s string) (model.Kind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pr", "pull", "pullrequest":
		return model.KindPullRequest, nil
	case "issue":
		return model.KindIssue, nil
	case "discussion":
		return model.KindDiscussion, nil
	case "release":
		return model.KindRelease, nil
	case "commit":
		return model.KindCommit, nil
	case "ci", "check", "checksuite":
		return model.KindCheckSuite, nil
	case "invite", "invitation":
		return model.KindInvitation, nil
	case "security", "alert":
		return model.KindSecurityAlert, nil
	case "other":
		return model.KindOther, nil
	}
	return "", &usageError{fmt.Errorf("unknown kind %q (want pr, issue, discussion, release, commit, ci, invite, security or other)", s)}
}

// parseSource maps the CLI spelling onto model.Source.
func parseSource(s string) (model.Source, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "inbox":
		return model.SourceInbox, nil
	case "prs", "myprs":
		return model.SourceMyPR, nil
	case "issues", "myissues":
		return model.SourceMyIssue, nil
	case "discussions":
		return model.SourceMyDiscussion, nil
	case "reviews":
		return model.SourceReviewRequest, nil
	}
	return "", &usageError{fmt.Errorf("unknown source %q (want inbox, prs, issues, discussions or reviews)", s)}
}

// writePlain renders items as one line each: the glyph lead cell (which is
// one fixed-width cell, padding included), repo, number, reason and title,
// newest first as stored. The lead comes from icons, so a row never builds a
// glyph of its own.
func writePlain(w io.Writer, items []model.Item, style icons.Style) error {
	if len(items) == 0 {
		_, err := fmt.Fprintln(w, "no notifications")
		return err
	}
	for _, it := range items {
		lead := style.GlyphItem(it)
		target := it.Repo
		if it.Number > 0 {
			target = fmt.Sprintf("%s#%d", it.Repo, it.Number)
		}
		line := fmt.Sprintf("%s%-40s %-16s %s", lead, truncate(target, 40), it.Reason, it.Title)
		if _, err := fmt.Fprintln(w, strings.TrimRight(line, " ")); err != nil {
			return err
		}
	}
	return nil
}

// truncate shortens s to at most n runes, appending an ellipsis.
func truncate(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// configuredStorePath resolves the database for this invocation. GITTS_DB
// overrides the XDG default so tests (and users) can point somewhere else.
func configuredStorePath(_ *App) string {
	if p := os.Getenv("GITTS_DB"); p != "" {
		return p
	}
	return config.StorePath()
}
