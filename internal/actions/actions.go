// Package actions holds what a user can do to an item: open it, mark it
// read, mark it done. The CLI, the TUI and the buttons on a notification card
// all go through here, so the three behave identically (section 11).
package actions

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"syscall"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/urlmap"
)

// API is the slice of GitHub the actions need. *ghapi.Client satisfies it.
type API interface {
	MarkThreadRead(ctx context.Context, threadID string) error
	MarkThreadDone(ctx context.Context, threadID string) error
	UnsubscribeThread(ctx context.Context, threadID string) error
	ResolveHTMLURL(ctx context.Context, apiURL string) (string, error)
}

// Store is the slice of the local database the actions need.
type Store interface {
	MarkRead(ctx context.Context, key string, unread bool) error
	MarkDone(ctx context.Context, key string, done bool) error
}

// Opener opens a URL in the browser.
type Opener interface {
	Open(ctx context.Context, rawURL string) error
}

// Handler performs the actions. Its fields are all optional: with no API the
// actions become local-only, which is what the TUI's optimistic updates and
// the offline path want.
type Handler struct {
	API   API
	Store Store
	Open  Opener
	Log   *slog.Logger

	// OpenMarksRead mirrors notify.open_marks_read: opening a card marks the
	// thread read unless the user turned that off.
	OpenMarksRead bool

	// Cache remembers resolved deep links so a second click on the same
	// release does not hit the API again (section 7).
	Cache *ghapi.URLCache
}

func (h *Handler) log() *slog.Logger {
	if h.Log != nil {
		return h.Log
	}
	return slog.Default()
}

// Resolve returns the exact URL an item should open. The pure mapping in
// urlmap answers for everything except releases, which only carry an id and
// need one API lookup (cached).
func (h *Handler) Resolve(ctx context.Context, it model.Item) (string, error) {
	if u := urlmap.Resolve(urlmap.Input{
		Host:             "",
		Kind:             it.Kind,
		WebURL:           it.WebURL,
		APIURL:           it.APIURL,
		LatestCommentURL: "",
		Reason:           it.Reason,
		Title:            it.Title,
		Repo:             it.Repo,
	}); u != "" {
		return u, nil
	}

	// Only a release gets this far.
	if h.API == nil || it.APIURL == "" {
		return "", fmt.Errorf("resolve %s: no URL and no API client", it.Key)
	}
	if h.Cache != nil {
		if u := h.Cache.Get(it.APIURL); u != "" {
			return u, nil
		}
	}
	u, err := h.API.ResolveHTMLURL(ctx, it.APIURL)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", it.Key, err)
	}
	// The API's own answer still has to pass the host/scheme allow-list.
	if !urlmap.Allowed(u, "") {
		return "", fmt.Errorf("resolve %s: refusing %q (not an https github.com URL)", it.Key, u)
	}
	if h.Cache != nil {
		h.Cache.Set(it.APIURL, u)
	}
	return u, nil
}

// OpenItem resolves the item's URL, opens it, and (when OpenMarksRead is set)
// marks the thread read. Opening is the action behind a card click or the
// Open button.
func (h *Handler) OpenItem(ctx context.Context, it model.Item) error {
	u, err := h.Resolve(ctx, it)
	if err != nil {
		return err
	}
	if h.Open == nil {
		return fmt.Errorf("open %s: no opener configured", it.Key)
	}
	if err := h.Open.Open(ctx, u); err != nil {
		return fmt.Errorf("open %s (%s): %w", it.Key, u, err)
	}
	h.log().Info("opened", "key", it.Key, "url", u)

	if !h.OpenMarksRead {
		return nil
	}
	if err := h.MarkRead(ctx, it); err != nil {
		// The browser already has the page; report the miss but do not undo
		// the open.
		return fmt.Errorf("opened %s but could not mark it read: %w", it.Key, err)
	}
	return nil
}

// MarkRead marks the thread read on GitHub and then in the local store. The
// API goes first: the store only ever records what GitHub accepted, so a
// failed call leaves nothing to roll back.
func (h *Handler) MarkRead(ctx context.Context, it model.Item) error {
	if h.API != nil && it.ThreadID != "" {
		if err := h.API.MarkThreadRead(ctx, it.ThreadID); err != nil {
			return fmt.Errorf("mark read %s: %w", it.Key, err)
		}
	}
	if h.Store != nil && it.Unread {
		if err := h.Store.MarkRead(ctx, it.Key, false); err != nil {
			return fmt.Errorf("mark read %s: %w", it.Key, err)
		}
	}
	h.log().Info("marked read", "key", it.Key)
	return nil
}

// MarkDone marks the thread done on GitHub (DELETE /notifications/threads/{id})
// and then marks it done in the local store. The API goes first: local state
// must not change if the API call fails.
func (h *Handler) MarkDone(ctx context.Context, it model.Item) error {
	if h.API != nil && it.ThreadID != "" {
		if err := h.API.MarkThreadDone(ctx, it.ThreadID); err != nil {
			return fmt.Errorf("mark done %s: %w", it.Key, err)
		}
	}
	if h.Store != nil {
		if err := h.Store.MarkDone(ctx, it.Key, true); err != nil {
			return fmt.Errorf("mark done %s: %w", it.Key, err)
		}
	}
	h.log().Info("marked done", "key", it.Key)
	return nil
}

// Unsubscribe removes the thread subscription on GitHub
// (DELETE /notifications/threads/{id}/subscription) and then marks the item
// done locally so it leaves the inbox. The API goes first: local state must
// not change if the API call fails.
func (h *Handler) Unsubscribe(ctx context.Context, it model.Item) error {
	if h.API == nil || it.ThreadID == "" {
		return fmt.Errorf("unsubscribe %s: no thread id / no API client", it.Key)
	}
	if err := h.API.UnsubscribeThread(ctx, it.ThreadID); err != nil {
		return fmt.Errorf("unsubscribe %s: %w", it.Key, err)
	}
	if h.Store != nil {
		if err := h.Store.MarkDone(ctx, it.Key, true); err != nil {
			return fmt.Errorf("unsubscribe %s (github ok, local store failed): %w", it.Key, err)
		}
	}
	h.log().Info("unsubscribed", "key", it.Key)
	return nil
}

// Browser opens URLs with the configured command, or with the first
// available of xdg-open, gio open, sensible-browser. Children are put in
// their own session so closing gitts never takes the browser with it.
type Browser struct {
	// Command overrides the auto-detection (config open.command).
	Command string
	// LookPath and Start are injectable so tests never launch anything.
	LookPath func(string) (string, error)
	Start    func(ctx context.Context, name string, args ...string) error
}

// NewBrowser builds a Browser with the real process helpers.
func NewBrowser(command string) *Browser {
	return &Browser{
		Command:  command,
		LookPath: exec.LookPath,
		Start:    startDetached,
	}
}

// Open opens rawURL in the browser.
func (b *Browser) Open(ctx context.Context, rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("open: empty URL")
	}
	name, args, err := b.resolve(rawURL)
	if err != nil {
		return err
	}
	return b.Start(ctx, name, args...)
}

// resolve picks the command line for a URL.
func (b *Browser) resolve(rawURL string) (string, []string, error) {
	look := b.LookPath
	if look == nil {
		look = exec.LookPath
	}
	if b.Command != "" {
		// A configured command is a program plus its arguments: split it
		// like a shell would, but never run a shell.
		fields := strings.Fields(b.Command)
		if len(fields) == 0 {
			return "", nil, fmt.Errorf("open.command is blank")
		}
		path, err := look(fields[0])
		if err != nil {
			return "", nil, fmt.Errorf("open.command %q not found: %w", fields[0], err)
		}
		return path, append(fields[1:], rawURL), nil
	}
	for _, candidate := range [][]string{{"xdg-open"}, {"gio", "open"}, {"sensible-browser"}} {
		if path, err := look(candidate[0]); err == nil {
			args := append(append([]string{}, candidate[1:]...), rawURL)
			return path, args, nil
		}
	}
	return "", nil, fmt.Errorf("no browser opener found (tried xdg-open, gio open, sensible-browser; set open.command)")
}

// startDetached starts a process in its own session and reaps it in the
// background, so the caller never blocks on a browser that stays open.
func startDetached(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
