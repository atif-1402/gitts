package notify

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SendBackend delivers notifications by spawning notify-send.
// It is the fallback when D-Bus is unavailable or lacks actions.
type SendBackend struct {
	log     *slog.Logger
	bin     string
	version string
	actions bool
	replace bool

	mu      sync.Mutex
	nextID  uint32
	byKey   map[string]uint32
	onEvent func(Event)
	sem     chan struct{}
	timeout time.Duration
}

// NewNotifySendBackend creates a notify-send backend. It probes --version to
// decide whether -A/--action is supported (libnotify >= 0.8).
func NewNotifySendBackend(log *slog.Logger) (*SendBackend, error) {
	if log == nil {
		log = slog.Default()
	}
	bin, err := exec.LookPath("notify-send")
	if err != nil {
		return nil, fmt.Errorf("notify-send not found: %w", err)
	}
	b := &SendBackend{log: log, bin: bin, byKey: map[string]uint32{}, sem: make(chan struct{}, 16), timeout: 10 * time.Minute}
	b.detect()
	return b, nil
}

func (b *SendBackend) detect() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, b.bin, "--version").CombinedOutput()
	if err != nil {
		// Unknown version: be conservative, no actions.
		b.log.Warn("notify-send --version failed; sending without actions", "err", err)
		return
	}
	v := strings.TrimSpace(string(out))
	b.version = v
	// parse "notify-send 0.8.3" or similar
	major, minor := parseNotifySendVersion(v)
	b.actions = major > 0 || (major == 0 && minor >= 8)
	b.replace = b.actions // same era; --replace-id supported in modern notify-send
	if !b.actions {
		b.log.Warn("notify-send too old for actions; sending without action buttons", "version", v)
	}
}

func parseNotifySendVersion(s string) (int, int) {
	// find first digit sequence like 0.8
	fields := strings.Fields(s)
	for _, f := range fields {
		parts := strings.Split(f, ".")
		if len(parts) >= 2 {
			maj, err1 := strconv.Atoi(strings.TrimLeft(parts[0], "v"))
			minor, err2 := strconv.Atoi(parts[1])
			if err1 == nil && err2 == nil {
				return maj, minor
			}
		}
	}
	return 0, 0
}

// Show spawns notify-send and parses the chosen action key from stdout.
func (b *SendBackend) Show(ctx context.Context, card Card) (uint32, error) {
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	if card.Key != "" {
		b.byKey[card.Key] = id
	}
	fn := b.onEvent
	b.mu.Unlock()

	args := []string{"-a", "gitts"}
	if card.Icon != "" {
		args = append(args, "-i", card.Icon)
	}
	if card.TimeoutMS > 0 {
		args = append(args, "-t", strconv.Itoa(int(card.TimeoutMS)))
	}
	// urgency
	urg := "normal"
	if v, ok := card.Hints["urgency"]; ok {
		switch fmt.Sprint(v.Value()) {
		case "2":
			urg = "critical"
		case "0":
			urg = "low"
		}
	}
	args = append(args, "-u", urg)
	if b.replace && card.Replaces > 0 {
		args = append(args, "--replace-id", strconv.FormatUint(uint64(card.Replaces), 10))
	}
	// actions
	actionKeys := map[string]string{}
	if b.actions && len(card.Actions) > 0 {
		for i := 0; i+1 < len(card.Actions); i += 2 {
			key := card.Actions[i]
			label := card.Actions[i+1]
			args = append(args, "-A", key+"="+label)
			actionKeys[key] = label
		}
	}
	// title/body go after -- so they are never parsed as options.
	args = append(args, "--", card.Summary, card.Body)

	// notify-send may block waiting for action; run in goroutine with bounds.
	// Acquire semaphore (blocks until a slot is free or ctx is done).
	select {
	case b.sem <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	go func() {
		defer func() { <-b.sem }()
		cctx, cancel := context.WithTimeout(context.Background(), b.timeout)
		defer cancel()
		cmd := exec.CommandContext(cctx, b.bin, args...)
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		err := cmd.Run()
		if err != nil {
			// timeout or exit error; no action
			b.log.Debug("notify-send finished", "err", err, "output", strings.TrimSpace(out.String()))
			return
		}
		action := strings.TrimSpace(out.String())
		if action == "" || fn == nil {
			return
		}
		// notify-send prints the action key
		if _, ok := actionKeys[action]; ok || action == ActionDefault || action == ActionOpen || action == ActionRead || action == ActionDone || action == ActionOpenInbox {
			fn(Event{ID: id, Key: card.Key, Action: action})
		}
	}()
	_ = ctx
	return id, nil
}

// OnEvent registers the action handler.
func (b *SendBackend) OnEvent(fn func(Event)) func() {
	b.mu.Lock()
	b.onEvent = fn
	b.mu.Unlock()
	return func() { b.mu.Lock(); b.onEvent = nil; b.mu.Unlock() }
}

// Has reports coarse capabilities derived from notify-send version.
func (b *SendBackend) Has(capability string) bool {
	switch capability {
	case "actions":
		return b.actions
	case "body":
		return true
	case "persistence":
		return false
	case "icon-static":
		return true
	default:
		return false
	}
}

// Capabilities lists advertised capabilities.
func (b *SendBackend) Capabilities() []string {
	caps := []string{"body", "icon-static"}
	if b.actions {
		caps = append(caps, "actions")
	}
	return caps
}

// Server reports backend identity.
func (b *SendBackend) Server() ServerInfo {
	return ServerInfo{Name: "notify-send", Version: b.version}
}

// ReplacingID returns the last id for a key (best effort).
func (b *SendBackend) ReplacingID(key string) uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.byKey[key]
}

// Close is a no-op.
func (b *SendBackend) Close() error { return nil }
