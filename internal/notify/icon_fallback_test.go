package notify

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/atif-1402/gitts/internal/config"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/testutil"
)

type captureBackend struct{ cards []Card }

func (c *captureBackend) Show(_ context.Context, card Card) (uint32, error) {
	c.cards = append(c.cards, card)
	return 1, nil
}
func (c *captureBackend) OnEvent(func(Event)) func() { return func() {} }
func (c *captureBackend) Has(name string) bool {
	return name == "actions" || name == "body" || name == "icon-static"
}
func (c *captureBackend) Capabilities() []string    { return []string{"actions", "body", "icon-static"} }
func (c *captureBackend) Server() ServerInfo        { return ServerInfo{Name: "fake"} }
func (c *captureBackend) ReplacingID(string) uint32 { return 0 }
func (c *captureBackend) Close() error              { return nil }

func TestIconFallbackToMailUnread(t *testing.T) {
	testutil.Isolate(t)
	// Use a state dir path that cannot be written (parent is a file).
	badParent := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(badParent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(badParent, "child")
	cb := &captureBackend{}
	n := NewNotifier(cb, &Sound{Command: "true", Log: slog.New(slog.DiscardHandler)}, badDir, slog.New(slog.DiscardHandler))
	cfg := config.Defaults()
	cfg.Notify.Enabled = true
	cfg.Icons.Mode = "image"
	_, err := n.Notify(context.Background(), *cfg, []model.Item{{Key: "k", Repo: "o/r", Kind: model.KindIssue, Number: 1, Title: "T", WebURL: "u", ThreadID: "t1", Reason: "mention"}})
	if err != nil {
		t.Fatalf("Notify: %v", err)
	}
	if len(cb.cards) != 1 {
		t.Fatalf("cards=%d", len(cb.cards))
	}
	if cb.cards[0].Icon != "mail-unread" {
		t.Fatalf("icon=%q want mail-unread", cb.cards[0].Icon)
	}
}
