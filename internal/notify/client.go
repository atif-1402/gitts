// Package notify sends desktop notifications over the freedesktop D-Bus
// API and plays the chime. It is the daemon's output side: poller finds
// what's new, notify tells the human.
package notify

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// The freedesktop notification API (section 6).
const (
	notifDest  = "org.freedesktop.Notifications"
	notifPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifIface = "org.freedesktop.Notifications"

	// appID is what the server shows as the source of the card.
	appID = "gitts"

	// cardTTL is how long a notification id stays routable after it was
	// shown. Cards expire in about a minute, so a quarter of an hour is
	// generous; the map is swept on every Show and bounded regardless.
	cardTTL = 15 * time.Minute
	// maxCards bounds the id map so a long-lived daemon cannot grow it
	// without limit.
	maxCards = 256
)

// Card is one notification to show.
type Card struct {
	// Key identifies what the card is about (usually model.Item.Key). It
	// comes back on ActionInvoked as the x-gitts-key hint, so the daemon can
	// route a click to the right item.
	Key string
	// Summary is the bold first line, body the text below it.
	Summary string
	Body    string
	// Icon is a file path for the app icon; empty means no image.
	Icon string
	// Actions is a flat list of key,label pairs, as the API wants it.
	Actions []string
	// Hints are the a{sv} hints: urgency, image-path, desktop-entry, ...
	Hints map[string]dbus.Variant
	// TimeoutMS is the expire timeout; 0 means "never expire on its own".
	TimeoutMS int32
	// Replaces updates an already-visible card instead of stacking a new
	// one; 0 starts a new card.
	Replaces uint32
}

// Event is an action press or a close, delivered by the server.
type Event struct {
	ID     uint32
	Key    string // x-gitts-key of the card, may be empty
	Action string // "default", "read", "done", ...; empty when the card closed
	Reason uint32 // NotificationClosed reason; only meaningful when Action is ""
}

// cardInfo is what the daemon remembers about a card it showed.
type cardInfo struct {
	key     string
	shownAt time.Time
}

// Client is the one long-lived D-Bus connection the daemon keeps: it shows
// cards and receives ActionInvoked / NotificationClosed (section 6).
//
// A nil *Client is usable and means "no notification server": every call
// reports the problem and nothing is sent, so the daemon keeps polling when
// D-Bus is unavailable.
type Client struct {
	conn *dbus.Conn
	log  *slog.Logger

	mu      sync.Mutex
	caps    map[string]bool
	cards   map[uint32]cardInfo
	byKey   map[string]uint32 // item key -> visible card id (replace_id)
	onEvent func(Event)
	server  ServerInfo
	closed  bool
}

// ServerInfo is what GetServerInformation reported.
type ServerInfo struct {
	Name        string `json:"name"`
	Vendor      string `json:"vendor"`
	Version     string `json:"version"`
	SpecVersion string `json:"spec_version"`
}

// Connect dials the session bus and asks the server what it can do. It fails
// (rather than panics) when there is no bus or no server, which is the
// fallback the daemon logs and works around.
func Connect(log *slog.Logger) (*Client, error) {
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, fmt.Errorf("session bus: %w", err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("bus auth: %w", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("bus hello: %w", err)
	}
	return newClient(conn, log)
}

// ConnectAddress dials a specific bus address. Tests use it to talk to a
// private dbus-daemon instead of the desktop's.
func ConnectAddress(address string, log *slog.Logger) (*Client, error) {
	conn, err := dbus.Connect(address)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", address, err)
	}
	return newClient(conn, log)
}

func newClient(conn *dbus.Conn, log *slog.Logger) (*Client, error) {
	if log == nil {
		log = slog.Default()
	}
	c := &Client{
		conn:  conn,
		log:   log,
		caps:  map[string]bool{},
		cards: map[uint32]cardInfo{},
		byKey: map[string]uint32{},
	}

	if err := c.query(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := c.listen(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

// query reads the server's capabilities and identity once, at connect time.
func (c *Client) query() error {
	obj := c.conn.Object(notifDest, notifPath)

	var caps []string
	if err := obj.Call(notifIface+".GetCapabilities", 0).Store(&caps); err != nil {
		return fmt.Errorf("GetCapabilities: %w", err)
	}
	c.mu.Lock()
	for _, k := range caps {
		c.caps[k] = true
	}
	c.mu.Unlock()

	var name, vendor, version, spec string
	if err := obj.Call(notifIface+".GetServerInformation", 0).Store(&name, &vendor, &version, &spec); err != nil {
		// Informational only: a server that cannot answer this still works.
		c.log.Debug("GetServerInformation failed", "err", err)
	}
	c.mu.Lock()
	c.server = ServerInfo{Name: name, Vendor: vendor, Version: version, SpecVersion: spec}
	c.mu.Unlock()

	c.log.Debug("notification server",
		"name", name, "vendor", vendor, "version", version, "capabilities", caps)
	return nil
}

// listen registers the two signal matches and starts the goroutine that
// routes them (section 6).
func (c *Client) listen() error {
	for _, member := range []string{"ActionInvoked", "NotificationClosed"} {
		if err := c.conn.AddMatchSignal(
			dbus.WithMatchInterface(notifIface),
			dbus.WithMatchMember(member),
		); err != nil {
			return fmt.Errorf("match %s: %w", member, err)
		}
	}
	ch := make(chan *dbus.Signal, 32)
	c.conn.Signal(ch)
	go c.loop(ch)
	return nil
}

// loop is the single goroutine that reads notification signals. The channel
// is closed when the connection closes, which ends it.
func (c *Client) loop(ch chan *dbus.Signal) {
	for sig := range ch {
		if sig == nil || sig.Path != notifPath {
			continue
		}
		switch sig.Name {
		case notifIface + ".ActionInvoked":
			if len(sig.Body) < 2 {
				continue
			}
			id, okID := sig.Body[0].(uint32)
			action, okAction := sig.Body[1].(string)
			if !okID || !okAction {
				continue
			}
			c.dispatch(Event{ID: id, Key: c.keyOf(id), Action: action})

		case notifIface + ".NotificationClosed":
			if len(sig.Body) < 2 {
				continue
			}
			id, okID := sig.Body[0].(uint32)
			reason, okReason := sig.Body[1].(uint32)
			if !okID || !okReason {
				continue
			}
			key := c.forget(id)
			c.dispatch(Event{ID: id, Key: key, Reason: reason})
		}
	}
}

// dispatch hands an event to the registered handler, outside the lock.
func (c *Client) dispatch(ev Event) {
	c.mu.Lock()
	fn := c.onEvent
	c.mu.Unlock()
	if fn == nil {
		return
	}
	fn(ev)
}

// OnEvent registers the handler for action and close events. It returns a
// function that removes it again.
func (c *Client) OnEvent(fn func(Event)) func() {
	c.mu.Lock()
	c.onEvent = fn
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.onEvent = nil
		c.mu.Unlock()
	}
}

// Has reports whether the server advertised the given capability.
func (c *Client) Has(capability string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.caps[capability]
}

// Capabilities returns the advertised capabilities, sorted.
func (c *Client) Capabilities() []string {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.caps))
	for k := range c.caps {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Server returns what the server said about itself.
func (c *Client) Server() ServerInfo {
	if c == nil {
		return ServerInfo{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.server
}

// Show sends one card and returns the id the server assigned. It updates the
// id map used to route actions back to the item.
func (c *Client) Show(ctx context.Context, card Card) (uint32, error) {
	if c == nil {
		return 0, fmt.Errorf("notify: no notification server (D-Bus is unavailable)")
	}
	hints := card.Hints
	if hints == nil {
		hints = map[string]dbus.Variant{}
	}
	// The key travels with the card so an action can be routed even after a
	// restart has lost the in-memory map.
	if card.Key != "" {
		hints["x-gitts-key"] = dbus.MakeVariant(card.Key)
	}

	obj := c.conn.Object(notifDest, notifPath)
	call := obj.CallWithContext(ctx, notifIface+".Notify", 0,
		appID,         // app_name
		card.Replaces, // replaces_id (uint32)
		card.Icon,     // app_icon
		card.Summary,
		card.Body,
		card.Actions,
		hints,
		card.TimeoutMS,
	)
	if call.Err != nil {
		return 0, fmt.Errorf("Notify: %w", call.Err)
	}
	var id uint32
	if err := call.Store(&id); err != nil {
		return 0, fmt.Errorf("Notify reply: %w", err)
	}

	c.remember(id, card.Key, card.Replaces)
	return id, nil
}

// remember records a shown card, replacing what the same key had before, and
// sweeps anything old: bounded and TTL-cleaned, as section 6 asks.
func (c *Client) remember(id uint32, key string, replaces uint32) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	for oldID, info := range c.cards {
		if now.Sub(info.shownAt) > cardTTL || (replaces != 0 && oldID == replaces) {
			delete(c.cards, oldID)
			if k := c.byKey[key]; k == oldID {
				delete(c.byKey, key)
			}
		}
	}
	// Absolute bound: drop the oldest cards if a burst outran the sweep.
	for len(c.cards) >= maxCards {
		var oldestID uint32
		var oldest time.Time
		first := true
		for oid, info := range c.cards {
			if first || info.shownAt.Before(oldest) {
				oldestID, oldest, first = oid, info.shownAt, false
			}
		}
		delete(c.cards, oldestID)
		for k, v := range c.byKey {
			if v == oldestID {
				delete(c.byKey, k)
			}
		}
	}

	c.cards[id] = cardInfo{key: key, shownAt: now}
	if key != "" {
		c.byKey[key] = id
	}
}

// keyOf looks up a card's item key.
func (c *Client) keyOf(id uint32) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cards[id].key
}

// forget drops a closed card and returns its key.
func (c *Client) forget(id uint32) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	info, ok := c.cards[id]
	if !ok {
		return ""
	}
	delete(c.cards, id)
	if k := info.key; k != "" && c.byKey[k] == id {
		delete(c.byKey, k)
	}
	return info.key
}

// ReplacingID returns the id of the visible card for key, or 0 when there is
// none. The daemon passes it as replaces_id so a card updates in place
// instead of stacking (section 6).
func (c *Client) ReplacingID(key string) uint32 {
	if c == nil || key == "" {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id, ok := c.byKey[key]
	if !ok {
		return 0
	}
	if info, live := c.cards[id]; !live || time.Since(info.shownAt) > cardTTL {
		delete(c.byKey, key)
		return 0
	}
	return id
}

// Close shuts the long-lived connection down (graceful shutdown, section 11).
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	return c.conn.Close()
}
