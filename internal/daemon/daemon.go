// Package daemon wires the poller, notifier, IPC socket, config reload and
// systemd lifecycle into the long-running `gitts daemon` process (section 11).
package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/coreos/go-systemd/v22/daemon"
	"github.com/fsnotify/fsnotify"

	"github.com/atif-1402/gitts/internal/actions"
	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/ipc"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/notify"
	"github.com/atif-1402/gitts/internal/poller"
	"github.com/atif-1402/gitts/internal/store"
)

// Options configure the daemon.
type Options struct {
	ConfigPath string
	StorePath  string
	SocketPath string
	StateDir   string
	Log        *slog.Logger
	// Now is an optional clock for tests. Zero means time.Now.
	Now func() time.Time
}

// Daemon is the running gitts service.
type notifier interface {
	Notify(ctx context.Context, cfg config.Config, items []model.Item) (notify.Result, error)
	NotifySnoozeOver(ctx context.Context, cfg config.Config, it model.Item) error
}

// Daemon is the running gitts notification service.
type Daemon struct {
	opts Options
	log  *slog.Logger

	mu      sync.RWMutex
	cfg     *config.Config
	cfgPath string

	store         *store.Store
	client        *ghapi.Client
	poller        *poller.Poller
	notifier      notifier
	dbus          *notify.Client
	ipc           *ipc.Server
	sourcePollers []*poller.SourcePoller

	// last is the most recent poll result, reported by status/refresh.
	last poller.Result

	// urlCache avoids re-resolving release URLs.
	urlCache *ghapi.URLCache

	// nowFn is injectable for tests (snooze expiry). Zero means time.Now.
	nowFn func() time.Time
}

// Run loads everything, starts serving, and blocks until ctx is cancelled or
// a stop signal arrives. It returns nil on a clean shutdown.
func Run(ctx context.Context, opts Options) error {
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	d := &Daemon{opts: opts, log: opts.Log, urlCache: ghapi.NewURLCache(30 * time.Minute), nowFn: opts.Now}
	return d.run(ctx)
}

func (d *Daemon) clock() time.Time {
	if d.nowFn != nil {
		return d.nowFn()
	}
	return time.Now()
}

// sweepSnoozes notifies and clears any snoozes that have expired. It is safe
// to call repeatedly; ClearSnooze makes each expiry fire once.
func (d *Daemon) sweepSnoozes(ctx context.Context) {
	now := d.clock()
	items, err := d.store.ExpiredSnoozes(ctx, now)
	if err != nil {
		d.log.Warn("snooze sweep: list expired", "err", err)
		return
	}
	if len(items) == 0 {
		return
	}
	d.mu.RLock()
	cfg := d.cfg
	d.mu.RUnlock()
	if cfg == nil {
		cfg = config.Defaults()
	}
	for _, it := range items {
		if d.notifier != nil {
			if err := d.notifier.NotifySnoozeOver(ctx, *cfg, it); err != nil {
				d.log.Warn("snooze over notify failed", "key", it.Key, "err", err)
				// Still clear so a broken backend doesn't spam every sweep.
			}
		}
		if err := d.store.ClearSnooze(ctx, it.Key); err != nil {
			d.log.Warn("clear expired snooze failed", "key", it.Key, "err", err)
		} else {
			d.log.Info("snooze expired", "key", it.Key, "title", it.Title)
		}
	}
}

// nextSnoozeDuration returns the duration until the next snoozed item expires.
// ok is false when nothing is snoozed.
func (d *Daemon) nextSnoozeDuration(ctx context.Context) (time.Duration, bool) {
	now := d.clock()
	t, ok, err := d.store.NextSnooze(ctx, now)
	if err != nil {
		d.log.Warn("next snooze lookup failed", "err", err)
		return 0, false
	}
	if !ok {
		return 0, false
	}
	dur := t.Sub(now)
	if dur < 0 {
		dur = 0
	}
	return dur, true
}

func (d *Daemon) run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	d.cfgPath = d.opts.ConfigPath
	if d.cfgPath == "" {
		d.cfgPath = config.File()
	}
	cfg := d.loadConfig()
	d.mu.Lock()
	d.cfg = cfg
	d.mu.Unlock()

	// Single-instance guard: a lock file next to the socket. The daemon
	// owns the poller; two daemons would fight over baselines and spam.
	lockPath := d.socketPath() + ".lock"
	lock, err := acquireLock(lockPath)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close(); _ = os.Remove(lockPath) }()

	st, err := store.Open(d.storePath())
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	d.store = st
	defer func() { _ = st.Close() }()

	gh, err := ghapi.New(ghapi.Options{Host: cfg.GitHub.Host, Log: d.log})
	if err != nil {
		return fmt.Errorf("github client: %w", err)
	}
	d.client = gh
	d.poller = poller.New(gh, st, d.log)

	// M3: optional GraphQL sources (best effort).
	gql, gqlErr := ghapi.NewGraphQLClient(ghapi.Options{Host: cfg.GitHub.Host, Log: d.log})
	var sourcePollers []*poller.SourcePoller
	if gqlErr != nil {
		d.log.Warn("graphql unavailable; watched sources disabled", "err", gqlErr)
	} else {
		sourcePollers = []*poller.SourcePoller{
			poller.NewSourcePoller(model.SourceReviewRequest, poller.SourceFunc(gql.ReviewRequests), st, d.log).WithRefetch(gql.FetchPR),
			poller.NewSourcePoller(model.SourceMyPR, poller.SourceFunc(gql.MyPRs), st, d.log).WithRefetch(gql.FetchPR),
			poller.NewSourcePoller(model.SourceMyIssue, poller.SourceFunc(gql.MyIssues), st, d.log).WithRefetch(gql.FetchIssue),
			poller.NewSourcePoller(model.SourceMyDiscussion, poller.SourceFunc(gql.MyDiscussions), st, d.log).WithRefetch(gql.FetchDiscussion),
		}
		d.sourcePollers = sourcePollers
	}

	// Notification backend (Job A): auto = dbus, fallback to notify-send.
	var backend notify.Backend
	backendName := cfg.Notify.Backend
	if backendName == "" {
		backendName = "auto"
	}
	switch backendName {
	case "notify-send":
		ns, err := notify.NewNotifySendBackend(d.log)
		if err != nil {
			d.log.Warn("notify-send backend unavailable; notifications disabled", "err", err)
		} else {
			backend = ns
			d.log.Info("notification backend", "backend", "notify-send")
		}
	case "dbus":
		dbusClient, err := notify.Connect(d.log)
		if err != nil {
			d.log.Warn("D-Bus notification server unavailable; notifications disabled", "err", err)
		} else {
			backend = dbusClient
			d.dbus = dbusClient
			d.log.Info("notification backend", "backend", "dbus")
		}
	default: // auto
		dbusClient, err := notify.Connect(d.log)
		if err == nil && dbusClient.Has("actions") {
			backend = dbusClient
			d.dbus = dbusClient
			d.log.Info("notification backend", "backend", "dbus")
		} else {
			if err == nil {
				d.log.Warn("D-Bus server lacks actions capability; falling back to notify-send", "caps", dbusClient.Capabilities())
				_ = dbusClient.Close()
			} else {
				d.log.Warn("D-Bus unavailable; falling back to notify-send", "err", err)
			}
			ns, err2 := notify.NewNotifySendBackend(d.log)
			if err2 != nil {
				d.log.Warn("notify-send fallback unavailable; notifications disabled", "err", err2)
			} else {
				backend = ns
				d.log.Info("notification backend", "backend", "notify-send", "reason", "dbus fallback")
			}
		}
	}
	if backend != nil {
		defer func() { _ = backend.Close() }()
		backend.OnEvent(func(ev notify.Event) { d.handleEvent(context.Background(), ev) })
	}

	serverName := ""
	if backend != nil {
		serverName = backend.Server().Name
	}
	dnd := notify.NewDND(serverName)
	dnd.StartupCheck(ctx, d.log)
	sound := &notify.Sound{Log: d.log, DND: dnd}
	n := notify.NewNotifier(backend, sound, d.stateDir(), d.log)
	d.notifier = n

	srv := ipc.NewServer(d.socketPath(), d.handleIPC)
	d.ipc = srv
	if err := srv.Listen(); err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()

	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.Serve(ctx) }()

	// Config hot reload (volume/sound/icon/filter changes apply without a
	// restart, which is what `gitts test` relies on).
	go d.watchConfig(ctx)

	_, _ = daemon.SdNotify(false, daemon.SdNotifyReady+"\nSTATUS=polling GitHub notifications")
	d.log.Info("gitts daemon ready",
		"socket", d.socketPath(),
		"db", d.storePath(),
		"notifications", d.dbus != nil,
	)

	// Re-notify snoozes that expired while the daemon was down, then keep
	// a precise next-expiry timer armed. The periodic sweep is a safety net
	// so expiry survives restarts and missed timer wakeups.
	d.sweepSnoozes(ctx)
	snoozePeriodic := time.NewTicker(30 * time.Second)
	defer snoozePeriodic.Stop()
	snoozeTimer := time.NewTimer(24 * time.Hour)
	if !snoozeTimer.Stop() {
		select {
		case <-snoozeTimer.C:
		default:
		}
	}
	armSnooze := func() {
		if !snoozeTimer.Stop() {
			select {
			case <-snoozeTimer.C:
			default:
			}
		}
		dur, ok := d.nextSnoozeDuration(ctx)
		if !ok {
			snoozeTimer.Reset(24 * time.Hour)
			return
		}
		snoozeTimer.Reset(dur)
	}
	armSnooze()
	defer snoozeTimer.Stop()

	// First poll immediately, then on the server's interval.
	d.pollOnce(ctx, "startup")
	d.pollSources(ctx, sourcePollers, "startup")

	interval := d.interval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	slow := time.Duration(cfg.Poll.SlowInterval) * time.Second
	if slow <= 0 {
		slow = 5 * time.Minute
	}
	slowTicker := time.NewTicker(slow)
	defer slowTicker.Stop()

	watchdog := d.watchdogTicker()
	defer watchdog.Stop()

	for {
		select {
		case <-ctx.Done():
			d.log.Info("shutting down")
			_, _ = daemon.SdNotify(false, daemon.SdNotifyStopping)
			return nil
		case err := <-srvErr:
			if err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		case <-ticker.C:
			d.pollOnce(ctx, "tick")
			// The server may change the interval (X-Poll-Interval).
			next := d.interval()
			if next != interval {
				interval = next
				ticker.Reset(interval)
			}
		case <-slowTicker.C:
			d.pollSources(ctx, sourcePollers, "tick")
		case <-snoozeTimer.C:
			d.sweepSnoozes(ctx)
			armSnooze()
		case <-snoozePeriodic.C:
			d.sweepSnoozes(ctx)
			armSnooze()
		case <-watchdog.C:
			_, _ = daemon.SdNotify(false, daemon.SdNotifyWatchdog)
		}
	}
}

func (d *Daemon) watchdogTicker() *time.Ticker {
	usec, err := daemon.SdWatchdogEnabled(false)
	if err != nil || usec == 0 {
		// No watchdog: return a ticker that never fires usefully.
		return time.NewTicker(24 * time.Hour)
	}
	// Ping at half the watchdog interval, as systemd recommends.
	dur := time.Duration(usec/2) * time.Microsecond
	if dur < 5*time.Second {
		dur = 5 * time.Second
	}
	return time.NewTicker(dur)
}

func (d *Daemon) interval() time.Duration {
	d.mu.RLock()
	cfg := d.cfg
	d.mu.RUnlock()
	minInterval := time.Duration(cfg.Poll.MinInterval) * time.Second
	if minInterval <= 0 {
		minInterval = 60 * time.Second
	}
	// The last poll result may carry the server's requested interval.
	d.mu.RLock()
	last := d.last
	d.mu.RUnlock()
	if last.Interval > minInterval {
		return last.Interval
	}
	return minInterval
}

func (d *Daemon) pollOnce(ctx context.Context, reason string) {
	cfg := d.config()
	pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	res, err := d.poller.Poll(pctx)
	if err != nil {
		d.log.Warn("poll failed", "reason", reason, "err", err)
		d.broadcast(ipc.Event{Type: "error", Data: map[string]any{"error": err.Error()}})
		return
	}

	d.mu.Lock()
	d.last = *res
	d.mu.Unlock()

	d.log.Info("poll",
		"reason", reason,
		"fetched", res.Fetched,
		"new", len(res.New),
		"not_modified", res.NotModified,
		"first_fetch", res.FirstFetch,
		"interval", res.Interval.String(),
	)

	// New items: notify once per batch. First fetch is the quiet baseline.
	if len(res.New) > 0 && !res.FirstFetch {
		if _, err := d.notifier.Notify(pctx, *cfg, res.New); err != nil {
			d.log.Warn("notify failed", "err", err)
		}
	}

	total, _ := d.store.Count(pctx, store.Filter{})
	unread, _ := d.store.Count(pctx, store.Filter{UnreadOnly: true})
	d.broadcast(ipc.Event{Type: "refresh", Data: map[string]any{
		"fetched":      res.Fetched,
		"new":          len(res.New),
		"total":        total,
		"unread":       unread,
		"not_modified": res.NotModified,
		"first_fetch":  res.FirstFetch,
		"interval":     res.Interval.String(),
	}})
}

func (d *Daemon) pollSources(ctx context.Context, pollers []*poller.SourcePoller, reason string) {
	if len(pollers) == 0 {
		return
	}
	cfg := d.config()
	for _, p := range pollers {
		res, err := p.Poll(ctx)
		if err != nil {
			d.log.Warn("source poll failed", "source", "m3", "reason", reason, "err", err)
			continue
		}
		if len(res.New) > 0 && !res.FirstFetch {
			for _, it := range res.New {
				_ = d.store.SetAttention(ctx, it.Key, true)
			}
			if _, err := d.notifier.Notify(ctx, *cfg, res.New); err != nil {
				d.log.Warn("notify failed", "err", err)
			}
		}
		d.log.Info("source poll", "reason", reason, "fetched", res.Fetched, "new", len(res.New), "first", res.FirstFetch)
	}
}

func (d *Daemon) handleIPC(ctx context.Context, req ipc.Request) (map[string]any, error) {
	switch req.Op {
	case ipc.OpRefresh:
		cfg := d.config()
		pctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		res, err := d.poller.Poll(pctx)
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		d.last = *res
		d.mu.Unlock()
		if len(res.New) > 0 && !res.FirstFetch {
			if _, err := d.notifier.Notify(pctx, *cfg, res.New); err != nil {
				d.log.Warn("notify failed", "err", err)
			}
		}
		d.pollSources(pctx, d.sourcePollers, "refresh")
		total, _ := d.store.Count(pctx, store.Filter{})
		unread, _ := d.store.Count(pctx, store.Filter{UnreadOnly: true})
		data := map[string]any{
			"fetched":      res.Fetched,
			"new":          len(res.New),
			"total":        total,
			"unread":       unread,
			"not_modified": res.NotModified,
			"first_fetch":  res.FirstFetch,
			"interval":     res.Interval.String(),
		}
		d.broadcast(ipc.Event{Type: "refresh", Data: data})
		return data, nil

	case ipc.OpStatus:
		d.mu.RLock()
		last := d.last
		cfg := d.cfg
		d.mu.RUnlock()
		total, _ := d.store.Count(ctx, store.Filter{})
		unread, _ := d.store.Count(ctx, store.Filter{UnreadOnly: true})
		return map[string]any{
			"total":         total,
			"unread":        unread,
			"last_fetched":  last.Fetched,
			"last_new":      len(last.New),
			"not_modified":  last.NotModified,
			"interval":      d.interval().String(),
			"config":        d.cfgPath,
			"socket":        d.socketPath(),
			"notifications": d.dbus != nil,
			"host":          cfg.GitHub.Host,
		}, nil

	case ipc.OpPing:
		return map[string]any{"pong": true}, nil
	default:
		return nil, fmt.Errorf("unknown op %q", req.Op)
	}
}

func (d *Daemon) handleEvent(ctx context.Context, ev notify.Event) {
	if ev.Action == "" {
		// Close event: nothing to do.
		return
	}
	key := ev.Key
	d.log.Info("notification action", "action", ev.Action, "key", key, "id", ev.ID)

	cfg := d.config()

	// Summary card actions.
	if key == "__summary__" {
		switch ev.Action {
		case notify.ActionDefault, notify.ActionOpen:
			d.openGitts(ctx, cfg)
			return
		case notify.ActionOpenInbox:
			d.openInbox(ctx, cfg)
			return
		}
	}

	if ev.Action == notify.ActionOpenInbox {
		d.openInbox(ctx, cfg)
		return
	}

	item, err := d.store.GetItem(ctx, key)
	if err != nil {
		d.log.Warn("action for unknown item", "key", key, "action", ev.Action, "err", err)
		return
	}

	ah := d.actionHandler(cfg)
	switch ev.Action {
	case notify.ActionDefault, notify.ActionOpen:
		if err := ah.OpenItem(ctx, item); err != nil {
			d.log.Warn("open failed", "key", key, "err", err)
		} else {
			_ = d.store.SetAttention(ctx, item.Key, false)
		}
	case notify.ActionRead:
		if err := ah.MarkRead(ctx, item); err != nil {
			d.log.Warn("mark read failed", "key", key, "err", err)
		}
	case notify.ActionDone:
		if err := ah.MarkDone(ctx, item); err != nil {
			d.log.Warn("mark done failed", "key", key, "err", err)
		}
	case notify.ActionOpenInbox:
		d.openInbox(ctx, cfg)
	default:
		d.log.Debug("unknown action", "action", ev.Action)
	}
}

func (d *Daemon) actionHandler(cfg *config.Config) *actions.Handler {
	return &actions.Handler{
		API:           d.client,
		Store:         d.store,
		Open:          actions.NewBrowser(cfg.Open.Command),
		Log:           d.log,
		OpenMarksRead: cfg.Notify.OpenMarksRead,
		Cache:         d.urlCache,
	}
}

func (d *Daemon) openInbox(ctx context.Context, cfg *config.Config) {
	host := cfg.GitHub.Host
	if host == "" {
		host = "github.com"
	}
	u := "https://" + host + "/notifications"
	b := actions.NewBrowser(cfg.Open.Command)
	if err := b.Open(ctx, u); err != nil {
		d.log.Warn("open inbox failed", "url", u, "err", err)
	}
}

func (d *Daemon) openGitts(ctx context.Context, cfg *config.Config) {
	name, args, ok := TerminalCommand(cfg.Open.TerminalCommand, os.Getenv("TERMINAL"), exec.LookPath)
	if ok {
		if err := startDetached(ctx, name, args...); err != nil {
			d.log.Warn("open gitts terminal launch failed; opening web inbox", "cmd", name, "err", err)
			d.openInbox(ctx, cfg)
			return
		}
		return
	}
	d.log.Info("no terminal found; opening web inbox instead")
	d.openInbox(ctx, cfg)
}

func startDetached(ctx context.Context, name string, args ...string) error {
	path, err := execLookPath(name)
	if err != nil {
		return fmt.Errorf("command %q not found: %w", name, err)
	}
	cmd := execCommand(ctx, path, args...)
	cmdSysProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", path, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (d *Daemon) broadcast(ev ipc.Event) {
	if d.ipc != nil {
		d.ipc.Broadcast(ev)
	}
}

func (d *Daemon) config() *config.Config {
	d.mu.RLock()
	cfg := d.cfg
	d.mu.RUnlock()
	return cfg
}

func (d *Daemon) loadConfig() *config.Config {
	cfg, err := config.Load(d.cfgPath)
	if err != nil {
		d.log.Warn("config not usable, using defaults", "path", d.cfgPath, "err", err)
		return config.Defaults()
	}
	return cfg
}

func (d *Daemon) watchConfig(ctx context.Context) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		d.log.Warn("config watch disabled", "err", err)
		return
	}
	defer func() { _ = w.Close() }()

	// Watch the directory, not the file: editors save by rename.
	dir := filepath.Dir(d.cfgPath)
	if err := w.Add(dir); err != nil {
		d.log.Warn("config watch disabled", "dir", dir, "err", err)
		return
	}

	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if filepath.Clean(ev.Name) != filepath.Clean(d.cfgPath) {
				continue
			}
			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
				continue
			}
			// Debounce editor save storms.
			if time.Since(last) < 250*time.Millisecond {
				continue
			}
			last = time.Now()
			cfg := d.loadConfig()
			d.mu.Lock()
			d.cfg = cfg
			d.mu.Unlock()
			d.log.Info("config reloaded", "path", d.cfgPath,
				"sound_volume", cfg.Sound.Volume,
				"sound_enabled", cfg.Sound.Enabled,
				"notify_enabled", cfg.Notify.Enabled)
		case err, ok := <-w.Errors:
			if !ok {
				return
			}
			d.log.Warn("config watch error", "err", err)
		}
	}
}

func (d *Daemon) socketPath() string {
	if d.opts.SocketPath != "" {
		return d.opts.SocketPath
	}
	if p := os.Getenv("GITTS_SOCKET"); p != "" {
		return p
	}
	return config.SocketPath()
}

func (d *Daemon) storePath() string {
	if d.opts.StorePath != "" {
		return d.opts.StorePath
	}
	return config.StorePath()
}

func (d *Daemon) stateDir() string {
	if d.opts.StateDir != "" {
		return d.opts.StateDir
	}
	return config.StateDir()
}

// acquireLock takes a non-blocking flock so two daemons don't poll at once.
func acquireLock(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("lock dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock open: %w", err)
	}
	// LOCK_EX|LOCK_NB via syscall.Flock.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another gitts daemon is already running (lock %s)", path)
	}
	_ = f.Truncate(0)
	_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
	return f, nil
}
