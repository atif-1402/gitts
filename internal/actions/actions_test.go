package actions

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/store"
)

type fakeOpener struct {
	mu   sync.Mutex
	urls []string
}

func (f *fakeOpener) Open(_ context.Context, rawURL string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.urls = append(f.urls, rawURL)
	return nil
}

func (f *fakeOpener) URLs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.urls))
	copy(out, f.urls)
	return out
}

func TestOpenMarksReadViaRealPATCH(t *testing.T) {
	// End-to-end at the action layer: open the URL, then PATCH the thread as
	// read, then flip unread=false in the local store.
	var (
		mu     sync.Mutex
		method string
		path   string
		body   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		body = string(b)
		mu.Unlock()
		w.WriteHeader(http.StatusResetContent)
	}))
	defer srv.Close()

	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	item := model.Item{
		Key:       "k1@2026-01-01T00:00:00Z",
		Source:    model.SourceInbox,
		ThreadID:  "T99",
		Kind:      model.KindIssue,
		Repo:      "atif-1402/gitts",
		Number:    1,
		Title:     "Glyph overlaps repo name",
		Reason:    "mention",
		WebURL:    "https://github.com/atif-1402/gitts/issues/1",
		APIURL:    "https://api.github.com/repos/atif-1402/gitts/issues/1",
		UpdatedAt: time.Now().UTC(),
		Unread:    true,
	}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	opener := &fakeOpener{}
	h := &Handler{API: api, Store: st, Open: opener, OpenMarksRead: true, Cache: ghapi.NewURLCache(time.Minute)}

	if err := h.OpenItem(context.Background(), item); err != nil {
		t.Fatalf("OpenItem: %v", err)
	}

	urls := opener.URLs()
	if len(urls) != 1 || urls[0] != "https://github.com/atif-1402/gitts/issues/1" {
		t.Fatalf("opened = %v", urls)
	}

	mu.Lock()
	gotMethod, gotPath, gotBody := method, path, body
	mu.Unlock()
	if gotMethod != http.MethodPatch || gotPath != "/notifications/threads/T99" {
		t.Fatalf("mark-read call = %s %s", gotMethod, gotPath)
	}
	if !strings.Contains(gotBody, `"read":true`) {
		t.Fatalf("body = %q", gotBody)
	}

	items, err := st.ListItems(context.Background(), store.Filter{})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || items[0].Unread {
		t.Fatalf("item after mark-read = %+v", items)
	}
}

func TestMarkDoneCallsDeleteAndUpdatesStore(t *testing.T) {
	var (
		mu     sync.Mutex
		method string
		path   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	item := model.Item{Key: "kdone@t", Source: model.SourceInbox, ThreadID: "T55", Kind: model.KindIssue, Repo: "o/r", Number: 1, Title: "t", Unread: true, UpdatedAt: time.Now().UTC()}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	h := &Handler{API: api, Store: st}
	if err := h.MarkDone(context.Background(), item); err != nil {
		t.Fatalf("MarkDone: %v", err)
	}

	mu.Lock()
	gotM, gotP := method, path
	mu.Unlock()
	if gotM != http.MethodDelete || gotP != "/notifications/threads/T55" {
		t.Fatalf("call = %s %s", gotM, gotP)
	}
	// local store must be marked done (API went first; this proves both).
	var done int
	if err := st.DB().QueryRowContext(context.Background(), `SELECT done FROM items WHERE key = ?`, item.Key).Scan(&done); err != nil {
		t.Fatalf("query done: %v", err)
	}
	if done != 1 {
		t.Fatalf("done = %d, want 1", done)
	}
}

func TestMarkDoneDoesNotMutateStoreOnAPIError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"boom"}`))
	}))
	defer srv.Close()
	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	item := model.Item{Key: "kdone2@t", Source: model.SourceInbox, ThreadID: "T56", Kind: model.KindIssue, Repo: "o/r", Number: 2, Title: "t", Unread: true, UpdatedAt: time.Now().UTC()}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	h := &Handler{API: api, Store: st}
	if err := h.MarkDone(context.Background(), item); err == nil {
		t.Fatal("expected error")
	}
	// Local state must NOT have changed.
	items, err := st.ListItems(context.Background(), store.Filter{UnreadOnly: true})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 || !items[0].Unread {
		t.Fatalf("local state changed despite API error: %+v", items)
	}
}

func TestUnsubscribeCallsDeleteSubscription(t *testing.T) {
	var (
		mu     sync.Mutex
		method string
		path   string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		path = r.URL.String()
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()
	item := model.Item{Key: "kunsub@t", Source: model.SourceInbox, ThreadID: "T77", Kind: model.KindIssue, Repo: "o/r", Number: 3, Title: "t", Unread: true, UpdatedAt: time.Now().UTC()}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	h := &Handler{API: api, Store: st}
	if err := h.Unsubscribe(context.Background(), item); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	mu.Lock()
	gotM, gotP := method, path
	mu.Unlock()
	if gotM != http.MethodDelete || gotP != "/notifications/threads/T77/subscription" {
		t.Fatalf("call = %s %s", gotM, gotP)
	}
}

func TestUnsubscribeDoesNotMutateStoreOnAPIError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"nope"}`))
	}))
	defer srv.Close()
	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()
	item := model.Item{Key: "kunsub2@t", Source: model.SourceInbox, ThreadID: "T78", Kind: model.KindIssue, Repo: "o/r", Number: 4, Title: "t", Unread: true, UpdatedAt: time.Now().UTC()}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}

	h := &Handler{API: api, Store: st}
	if err := h.Unsubscribe(context.Background(), item); err == nil {
		t.Fatal("expected error")
	}
	items, err := st.ListItems(context.Background(), store.Filter{UnreadOnly: true})
	if err != nil {
		t.Fatalf("ListItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("local state changed despite API error: %+v", items)
	}
}

func TestMarkReadOnlyDoesNotOpen(t *testing.T) {
	var (
		mu     sync.Mutex
		method string
	)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		method = r.Method
		mu.Unlock()
		w.WriteHeader(http.StatusResetContent)
	}))
	defer srv.Close()

	api, err := ghapi.New(ghapi.Options{APIURL: srv.URL, Token: "tok", Transport: srv.Client().Transport})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "gitts.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	item := model.Item{Key: "k2@t", Source: model.SourceInbox, ThreadID: "T2", Kind: model.KindIssue, Repo: "o/r", Number: 2, Title: "t", Unread: true, UpdatedAt: time.Now().UTC()}
	if err := st.UpsertItems(context.Background(), []model.Item{item}); err != nil {
		t.Fatalf("UpsertItems: %v", err)
	}
	opener := &fakeOpener{}
	h := &Handler{API: api, Store: st, Open: opener, OpenMarksRead: true, Cache: ghapi.NewURLCache(time.Minute)}
	if err := h.MarkRead(context.Background(), item); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if len(opener.URLs()) != 0 {
		t.Fatalf("MarkRead should not open a URL, got %v", opener.URLs())
	}
	mu.Lock()
	got := method
	mu.Unlock()
	if got != http.MethodPatch {
		t.Fatalf("method = %s, want PATCH", got)
	}
}
