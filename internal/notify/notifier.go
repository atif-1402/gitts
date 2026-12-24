package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/sanitize"
)

// Action keys. "default" is the card click on this server; "open" is the
// explicit button. Both mean open (section 6).
const (
	ActionDefault   = "default"
	ActionOpen      = "open"
	ActionRead      = "read"
	ActionDone      = "done"
	ActionOpenInbox = "open_inbox"
)

// OpenTarget tells the action handler what an action means.
type OpenTarget struct {
	// Item is the notification the card belongs to. Zero value for a
	// summary card that has no single item.
	Item model.Item
	// Summary means this came from a burst-summary card.
	Summary bool
	// Inbox opens github.com/notifications (the "Open inbox" action on a
	// summary card).
	Inbox bool
}

// Backend is the notification transport (D-Bus or notify-send).
type Backend interface {
	Show(ctx context.Context, card Card) (uint32, error)
	OnEvent(fn func(Event)) func()
	Has(capability string) bool
	Capabilities() []string
	Server() ServerInfo
	ReplacingID(key string) uint32
	Close() error
}

// Notifier turns new items into desktop notifications.
type Notifier struct {
	client   Backend
	sound    *Sound
	log      *slog.Logger
	stateDir string

	// Now is injectable for quiet-hours tests.
	Now func() time.Time
}

func (n *Notifier) logf() *slog.Logger {
	if n.log != nil {
		return n.log
	}
	return slog.Default()
}

// NewNotifier builds a Notifier. client may be nil (unavailable): in that
// case Notify reports the error so the daemon can log it and keep polling.
func NewNotifier(client Backend, sound *Sound, stateDir string, log *slog.Logger) *Notifier {
	if log == nil {
		log = slog.Default()
	}
	return &Notifier{client: client, sound: sound, stateDir: stateDir, log: log, Now: time.Now}
}

// Result reports what Notify did.
type Result struct {
	Sent       int  // cards actually handed to the server
	Summarised bool // one summary card was sent instead of individual cards
	Sound      bool // the chime was attempted
}

// Notify announces new items. It never mutates the store; the caller stores
// items before calling it. The chime plays once per batch (section 6).
func (n *Notifier) Notify(ctx context.Context, cfg config.Config, items []model.Item) (Result, error) {
	if !cfg.Notify.Enabled || len(items) == 0 {
		return Result{}, nil
	}
	if n.client == nil {
		return Result{}, fmt.Errorf("notify: no notification server (D-Bus unavailable)")
	}

	// Filter by quiet hours and per-rule mutes before deciding burst vs
	// individual. Muted/quiet items are still stored by the caller; they
	// just don't get a card or a sound.
	visible := filterVisible(cfg, items, n.now())
	if len(visible) == 0 {
		return Result{}, nil
	}

	iconPath, iconErr := n.iconPath(cfg)
	if iconErr != nil {
		// Fall back to a freedesktop icon-theme name.
		n.logf().Warn("icon file unavailable, falling back to mail-unread", "err", iconErr)
		iconPath = "mail-unread"
	}

	var (
		res Result
		err error
	)
	maxIndividual := cfg.Notify.MaxIndividual
	if maxIndividual < 0 {
		maxIndividual = 0
	}
	if len(visible) > maxIndividual {
		res.Summarised = true
		if sendErr := n.sendSummary(ctx, cfg, visible, iconPath); sendErr != nil {
			err = errors.Join(err, sendErr)
		} else {
			res.Sent = 1
		}
	} else {
		for _, it := range visible {
			if sendErr := n.sendItem(ctx, cfg, it, iconPath); sendErr != nil {
				err = errors.Join(err, sendErr)
				continue
			}
			res.Sent++
		}
	}

	// One chime per batch, and only when at least one card was handed to
	// the server (a total D-Bus failure should not make noise).
	if res.Sent > 0 && n.sound != nil && cfg.Sound.Enabled {
		res.Sound = true
		s := *n.sound
		s.Enabled = cfg.Sound.Enabled
		s.Volume = cfg.Sound.Volume
		s.File = cfg.Sound.File
		s.Command = cfg.Sound.Command
		s.RespectDND = cfg.Sound.RespectDND
		if playErr := s.Play(ctx); playErr != nil {
			// A missing player is not a daemon error.
			n.logf().Warn("chime failed", "err", playErr)
		}
	}
	return res, err
}

// NotifySnoozeOver sends a single "Snooze over" card for an expired snooze.
// It respects notify.enabled and degrades gracefully when no backend exists.
func (n *Notifier) NotifySnoozeOver(ctx context.Context, cfg config.Config, it model.Item) error {
	if !cfg.Notify.Enabled || n.client == nil {
		return nil
	}
	iconPath, iconErr := n.iconPath(cfg)
	if iconErr != nil {
		n.logf().Warn("icon file unavailable, falling back to mail-unread", "err", iconErr)
		iconPath = "mail-unread"
	}
	summary := it.Repo
	if summary == "" {
		summary = "gitts"
	}
	body := "Snooze over: " + it.Title
	var actions []string
	if n.client.Has("actions") {
		if it.ThreadID != "" {
			actions = []string{ActionDefault, "Open", ActionRead, "Mark read", ActionDone, "Done"}
		} else {
			actions = []string{ActionDefault, "Open"}
		}
	}
	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant("gitts"),
		"category":      dbus.MakeVariant("im.received"),
		"urgency":       dbus.MakeVariant(byte(1)),
	}
	if it.Key != "" {
		hints["x-gitts-key"] = dbus.MakeVariant(it.Key)
	}
	icon := ""
	useImage := cfg.Icons.Mode == "image" || cfg.Icons.Mode == ""
	if useImage && iconPath != "" && strings.HasPrefix(iconPath, "/") {
		icon = iconPath
		hints["image-path"] = dbus.MakeVariant(iconPath)
	}
	for k, v := range cfg.Notify.ExtraHints {
		if k == "" {
			continue
		}
		hints[k] = dbus.MakeVariant(v)
	}
	_, err := n.client.Show(ctx, Card{
		Key:       it.Key,
		Summary:   summary,
		Body:      body,
		Icon:      icon,
		Actions:   actions,
		Hints:     hints,
		TimeoutMS: int32(cfg.Notify.TimeoutMS),
	})
	return err
}

func (n *Notifier) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func (n *Notifier) iconPath(cfg config.Config) (string, error) {
	dir := n.stateDir
	if dir == "" {
		dir = config.StateDir()
	}
	if cfg.Icons.Mode == "none" {
		return "", nil
	}
	if cfg.Icons.File != "" {
		return FileIcon(dir, cfg.Icons.File)
	}
	// "image" is the default. In "nerd" mode we still keep the app icon
	// available (and fall back to it for summary cards), but item cards use
	// the glyph hint instead of the image.
	return AppIcon(dir)
}

func (n *Notifier) sendItem(ctx context.Context, cfg config.Config, it model.Item, iconPath string) error {
	summary := it.Repo
	body := bodyForItem(it)

	actions := []string{}
	if n.client != nil && n.client.Has("actions") {
		if it.ThreadID != "" {
			actions = []string{ActionDefault, "Open", ActionRead, "Mark read", ActionDone, "Done"}
		} else {
			// No thread id (M3 watched items): no mark-read/done action.
			actions = []string{ActionDefault, "Open"}
		}
	}
	// No body-markup capability => plain text (we never send markup tags,
	// but be explicit: no pango/markup escaping games, just text).
	_ = n.clientHas("body-markup") // informational; our bodies are plain

	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant("gitts"),
		"category":      dbus.MakeVariant("im.received"),
		"urgency":       dbus.MakeVariant(byte(1)), // normal
	}
	if it.Key != "" {
		hints["x-gitts-key"] = dbus.MakeVariant(it.Key)
	}

	useImage := cfg.Icons.Mode == "image" || cfg.Icons.Mode == ""
	icon := ""
	if useImage && iconPath != "" {
		icon = iconPath
		if strings.HasPrefix(iconPath, "/") {
			hints["image-path"] = dbus.MakeVariant(iconPath)
		}
	}
	if cfg.Icons.Mode == "nerd" {
		// Nerd glyph mode is an opt-in: set a generic hint via notify.extra_hints
		// (e.g. {"omarchy-glyph" = "61831"} / server-specific). No server-specific
		// hint is hardcoded by default.
		icon = ""
		delete(hints, "image-path")
	}
	for k, v := range cfg.Notify.ExtraHints {
		if k == "" {
			continue
		}
		// Values are strings in config; send as string variants.
		hints[k] = dbus.MakeVariant(v)
	}

	replaces := uint32(0)
	if cfg.Notify.ReplaceExisting && n.client != nil {
		replaces = n.client.ReplacingID(it.Key)
	}

	timeout := int32(cfg.Notify.TimeoutMS)
	if isPriority(cfg, it) {
		// High priority: keep it around longer and mark critical.
		timeout = 60000
		hints["urgency"] = dbus.MakeVariant(byte(2))
	}

	card := Card{
		Key:       it.Key,
		Summary:   summary,
		Body:      body,
		Icon:      icon,
		Actions:   actions,
		Hints:     hints,
		TimeoutMS: timeout,
		Replaces:  replaces,
	}
	_, err := n.client.Show(ctx, card)
	return err
}

func (n *Notifier) sendSummary(ctx context.Context, cfg config.Config, items []model.Item, iconPath string) error {
	noun := "notifications"
	if len(items) == 1 {
		noun = "notification"
	}
	summary := fmt.Sprintf("%d new GitHub %s", len(items), noun)
	body := summaryBody(items)

	actions := []string{}
	if n.client != nil && n.client.Has("actions") {
		// "Open gitts" launches the TUI; "Open inbox" opens the web inbox.
		actions = []string{
			ActionDefault, "Open gitts",
			ActionOpenInbox, "Open inbox",
		}
	}
	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant("gitts"),
		"category":      dbus.MakeVariant("im.received"),
		"urgency":       dbus.MakeVariant(byte(1)),
		"x-gitts-key":   dbus.MakeVariant("__summary__"),
	}
	icon := ""
	if iconPath != "" && cfg.Icons.Mode != "none" {
		icon = iconPath
		if strings.HasPrefix(iconPath, "/") {
			hints["image-path"] = dbus.MakeVariant(iconPath)
		}
	}
	if cfg.Icons.Mode == "nerd" {
		icon = ""
		delete(hints, "image-path")
	}
	for k, v := range cfg.Notify.ExtraHints {
		if k == "" {
			continue
		}
		hints[k] = dbus.MakeVariant(v)
	}

	card := Card{
		Key:       "__summary__",
		Summary:   "gitts",
		Body:      summary + "\n" + body,
		Icon:      icon,
		Actions:   actions,
		Hints:     hints,
		TimeoutMS: int32(cfg.Notify.TimeoutMS),
	}
	_, err := n.client.Show(ctx, card)
	return err
}

func (n *Notifier) clientHas(name string) bool {
	return n.client != nil && n.client.Has(name)
}

func bodyForItem(it model.Item) string {
	title := sanitize.Line(it.Title)
	num := ""
	if it.Number > 0 {
		num = fmt.Sprintf("#%d", it.Number)
	}
	actor := it.Actor
	switch it.Reason {
	case "merged":
		return fmt.Sprintf("PR %s merged: %s", num, title)
	case "closed":
		if it.Kind == model.KindPullRequest {
			return fmt.Sprintf("PR %s closed: %s", num, title)
		}
		return fmt.Sprintf("Issue %s closed: %s", num, title)
	case "reopened":
		return fmt.Sprintf("Issue %s reopened: %s", num, title)
	case "ci_failed":
		return fmt.Sprintf("CI failed on %s: %s", num, title)
	case "ci_fixed":
		return fmt.Sprintf("CI passing again on %s", num)
	case "approved":
		if actor != "" {
			return fmt.Sprintf("%s approved by %s", num, actor)
		}
		return fmt.Sprintf("%s approved: %s", num, title)
	case "changes_requested":
		if actor != "" {
			return fmt.Sprintf("%s: changes requested by %s", num, actor)
		}
		return fmt.Sprintf("Changes requested on %s: %s", num, title)
	case "review_requested":
		return fmt.Sprintf("Review requested on %s: %s", num, title)
	case "comment":
		return fmt.Sprintf("New comment on %s: %s", num, title)
	case "reply":
		return fmt.Sprintf("New reply on %s", title)
	case "answer_accepted":
		return fmt.Sprintf("Answer accepted: %s", title)
	}
	kind := model.KindLabel(it.Kind)
	reason := it.Reason
	if reason == "" {
		reason = "update"
	}
	return kind + " · " + reason + ": " + title
}

func summaryBody(items []model.Item) string {
	// A short preview of the newest few, so the card is useful at a glance.
	limit := 5
	if len(items) < limit {
		limit = len(items)
	}
	lines := make([]string, 0, limit)
	for i := 0; i < limit; i++ {
		it := items[i]
		lines = append(lines, "• "+sanitize.Line(it.Repo)+": "+sanitize.Line(it.Title))
	}
	if len(items) > limit {
		lines = append(lines, fmt.Sprintf("… and %d more", len(items)-limit))
	}
	return strings.Join(lines, "\n")
}

func isPriority(cfg config.Config, it model.Item) bool {
	for _, r := range cfg.Notify.PriorityReasons {
		if strings.EqualFold(r, it.Reason) {
			return true
		}
	}
	return false
}

func filterVisible(cfg config.Config, items []model.Item, now time.Time) []model.Item {
	out := make([]model.Item, 0, len(items))
	for _, it := range items {
		if muted(cfg, it) {
			continue
		}
		if inQuietHours(cfg.Notify.QuietHours, now) {
			continue
		}
		out = append(out, it)
	}
	return out
}

func muted(cfg config.Config, it model.Item) bool {
	for _, a := range cfg.Filters.MuteAuthors {
		if a != "" && strings.EqualFold(a, it.Actor) {
			return true
		}
	}
	for _, r := range cfg.Filters.MuteReasons {
		if r != "" && strings.EqualFold(r, it.Reason) {
			return true
		}
	}
	for _, glob := range cfg.Filters.MuteRepos {
		if ok, _ := filepath.Match(glob, it.Repo); ok {
			return true
		}
	}
	return false
}

func inQuietHours(spec string, now time.Time) bool {
	start, end, err := config.ParseQuietHours(spec)
	if err != nil || spec == "" {
		return false
	}
	mins := now.Hour()*60 + now.Minute()
	if start == end {
		return false
	}
	if start < end {
		return mins >= start && mins < end
	}
	// Wraps past midnight, e.g. 23:00-07:00.
	return mins >= start || mins < end
}
