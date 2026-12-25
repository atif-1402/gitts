package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atif-1402/gitts/internal/ghapi"
	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/poller"
	"github.com/atif-1402/gitts/internal/store"
	"github.com/atif-1402/gitts/internal/testutil"
)

// seedStore fills a temp store with a couple of inbox items, the way a poll
// would, and points GITTS_DB at it for the commands under test.
func seedStore(t *testing.T, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gitts.db")
	s, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("ETag", `"seed"`)
		w.Header().Set("X-Poll-Interval", "60")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)

	c, err := ghapi.New(ghapi.Options{
		Host:   "github.com",
		Token:  "test-token",
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		APIURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("ghapi.New: %v", err)
	}
	if _, err := poller.New(c, s, slog.New(slog.NewTextHandler(io.Discard, nil))).Poll(t.Context()); err != nil {
		t.Fatalf("seed Poll: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	t.Setenv("GITTS_DB", path)
}

const seedTwo = `[
  {"id":"111","unread":true,"reason":"mention","updated_at":"2026-12-24T07:00:00Z",
   "subject":{"title":"Fix the flaky test","url":"https://api.github.com/repos/o/r/issues/7","type":"Issue"},
   "repository":{"full_name":"o/r"}},
  {"id":"222","unread":false,"reason":"review_requested","updated_at":"2026-12-24T06:50:00Z",
   "subject":{"title":"Add the widget","url":"https://api.github.com/repos/o/r/pulls/42","type":"PullRequest"},
   "repository":{"full_name":"o/r"}}
]`

func TestListJSONShowsInbox(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	var out, errW strings.Builder
	code := ExecuteTo([]string{"list", "--json"}, &out, &errW)
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errW.String())
	}

	var items []model.Item
	if err := json.Unmarshal([]byte(out.String()), &items); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1 (default is unread only)", len(items))
	}
	it := items[0]
	if it.ThreadID != "111" || it.Repo != "o/r" || it.Number != 7 {
		t.Errorf("item = %+v", it)
	}
	if it.Kind != model.KindIssue {
		t.Errorf("Kind = %q", it.Kind)
	}
	if !strings.HasPrefix(it.WebURL, "https://github.com/o/r/issues/7") {
		t.Errorf("WebURL = %q", it.WebURL)
	}
}

func TestListAllIncludesRead(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	var out, errW strings.Builder
	if code := ExecuteTo([]string{"list", "--all", "--json"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errW.String())
	}
	var items []model.Item
	if err := json.Unmarshal([]byte(out.String()), &items); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(items) != 2 {
		t.Errorf("got %d items with --all, want 2", len(items))
	}
}

func TestListFilters(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"unread only", []string{"list", "--json"}, 1},
		{"all", []string{"list", "--all", "--json"}, 2},
		{"kind issue", []string{"list", "--all", "--kind", "issue", "--json"}, 1},
		{"kind pr", []string{"list", "--all", "--kind", "pr", "--json"}, 1},
		{"repo match", []string{"list", "--all", "--repo", "o/r", "--json"}, 2},
		{"repo miss", []string{"list", "--all", "--repo", "no/no", "--json"}, 0},
		{"reason", []string{"list", "--all", "--reason", "mention", "--json"}, 1},
		{"limit 1", []string{"list", "--all", "--limit", "1", "--json"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errW strings.Builder
			if code := ExecuteTo(tt.args, &out, &errW); code != ExitOK {
				t.Fatalf("exit = %d, stderr = %s", code, errW.String())
			}
			var items []model.Item
			if err := json.Unmarshal([]byte(out.String()), &items); err != nil {
				t.Fatalf("decode %q: %v", out.String(), err)
			}
			if len(items) != tt.want {
				t.Errorf("got %d items, want %d", len(items), tt.want)
			}
		})
	}
}

func TestListEmptyStoreIsAValidEmptyList(t *testing.T) {
	testutil.Isolate(t)
	t.Setenv("GITTS_DB", filepath.Join(t.TempDir(), "empty.db"))

	var out, errW strings.Builder
	if code := ExecuteTo([]string{"list", "--json"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errW.String())
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("output = %q, want [] (not null, not an error)", out.String())
	}

	// The human-readable form says so instead of printing nothing.
	out.Reset()
	if code := ExecuteTo([]string{"list"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), "no notifications") {
		t.Errorf("output = %q, want the empty message", out.String())
	}
}

func TestListUnknownKindIsAUsageError(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	var out, errW strings.Builder
	code := ExecuteTo([]string{"list", "--kind", "wibble"}, &out, &errW)
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d (usage)", code, ExitUsage)
	}
	if !strings.Contains(errW.String(), "unknown kind") {
		t.Errorf("stderr = %q", errW.String())
	}
}

func TestListUnknownSourceIsAUsageError(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	var out, errW strings.Builder
	code := ExecuteTo([]string{"list", "--source", "wibble"}, &out, &errW)
	if code != ExitUsage {
		t.Errorf("exit = %d, want %d (usage)", code, ExitUsage)
	}
	if !strings.Contains(errW.String(), "unknown source") {
		t.Errorf("stderr = %q", errW.String())
	}
}

func TestListPlainHasNoGlyphs(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	var out, errW strings.Builder
	if code := ExecuteTo([]string{"list", "--all", "--plain"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errW.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		for _, r := range line {
			if r >= 0xE000 && r <= 0xF8FF {
				t.Errorf("plain output contains a private-use glyph %#x in %q", r, line)
			}
		}
	}
	if !strings.Contains(out.String(), "o/r#42") {
		t.Errorf("output = %q, want the repo#number column", out.String())
	}
}

// TestListGlyphIsPadded is the spacing rule at the rendering boundary: every
// private-use glyph that reaches the terminal must be followed by the
// configured padding (two by default), and --plain must emit none at all.
func TestListGlyphIsPadded(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	for _, tc := range []struct {
		name    string
		args    []string
		padding int
		wantPUA bool
	}{
		{"default", []string{"list", "--all"}, 2, true},
		{"padding 4", []string{"list", "--all", "--config", paddingConfig(t, 4)}, 4, true},
		{"plain", []string{"list", "--all", "--plain"}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errW strings.Builder
			if code := ExecuteTo(tc.args, &out, &errW); code != ExitOK {
				t.Fatalf("exit = %d, stderr = %s", code, errW.String())
			}
			foundPUA := false
			for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
				runes := []rune(line)
				for i, r := range runes {
					if r < 0xE000 || r > 0xF8FF {
						continue
					}
					foundPUA = true
					following := 0
					for j := i + 1; j < len(runes) && runes[j] == ' '; j++ {
						following++
					}
					if following < tc.padding {
						t.Errorf("line %q: glyph has %d spaces after it, want %d",
							line, following, tc.padding)
					}
				}
			}
			if foundPUA != tc.wantPUA {
				t.Errorf("private-use glyphs present = %v, want %v (output %q)",
					foundPUA, tc.wantPUA, out.String())
			}
		})
	}
}

// paddingConfig writes a config with a custom icons.padding.
func paddingConfig(t *testing.T, padding int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "icons.toml")
	body := fmt.Sprintf("[icons]\ntui = \"nerd\"\npadding = %d\n", padding)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestCountPrintsOneNumber(t *testing.T) {
	testutil.Isolate(t)
	seedStore(t, seedTwo)

	var out, errW strings.Builder
	if code := ExecuteTo([]string{"count"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errW.String())
	}
	// count defaults to everything, so a status bar can show a total.
	if got := strings.TrimSpace(out.String()); got != "2" {
		t.Errorf("count = %q, want 2 (all by default)", got)
	}

	out.Reset()
	if code := ExecuteTo([]string{"count", "--unread"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	if got := strings.TrimSpace(out.String()); got != "1" {
		t.Errorf("count --unread = %q, want 1", got)
	}

	out.Reset()
	if code := ExecuteTo([]string{"count", "--json"}, &out, &errW); code != ExitOK {
		t.Fatalf("exit = %d", code)
	}
	var payload struct {
		Count int `json:"count"`
	}
	if err := json.Unmarshal([]byte(out.String()), &payload); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if payload.Count != 2 {
		t.Errorf("count = %d, want 2", payload.Count)
	}
}

// TestRefreshFetchesAndCounts is the M1 acceptance path end to end: refresh
// hits a (fake) live API, stores the inbox, then count reads it back.
func TestRefreshFetchesAndCounts(t *testing.T) {
	testutil.Isolate(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			t.Error("refresh sent no Authorization header")
		}
		w.Header().Set("ETag", `"live"`)
		w.Header().Set("X-Poll-Interval", "60")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, seedTwo)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("GH_TOKEN", "test-token")
	t.Setenv("GITTS_DB", filepath.Join(t.TempDir(), "gitts.db"))
	// Point the API at the fake server: refresh builds its own client, so
	// the test redirects it through the documented GITTS_API_URL seam.
	t.Setenv("GITTS_API_URL", srv.URL)

	var out, errW strings.Builder
	code := ExecuteTo([]string{"refresh", "--json"}, &out, &errW)
	if code != ExitOK {
		t.Fatalf("exit = %d, stderr = %s", code, errW.String())
	}
	var payload struct {
		Fetched    int  `json:"fetched"`
		New        int  `json:"new"`
		Total      int  `json:"total"`
		Unread     int  `json:"unread"`
		FirstFetch bool `json:"first_fetch"`
		Unchanged  bool `json:"unchanged"`
	}
	if err := json.Unmarshal([]byte(out.String()), &payload); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if payload.Fetched != 2 || payload.Total != 2 || payload.Unread != 1 {
		t.Errorf("payload = %+v, want fetched/total 2 and unread 1", payload)
	}
	if !payload.FirstFetch {
		t.Error("first_fetch = false, want true (this is the quiet baseline)")
	}
	if payload.New != 0 {
		t.Errorf("new = %d, want 0 on the first fetch", payload.New)
	}

	// And now `count` agrees, without touching the network.
	out.Reset()
	if code := ExecuteTo([]string{"count"}, &out, &errW); code != ExitOK {
		t.Fatalf("count exit = %d, stderr = %s", code, errW.String())
	}
	if got := strings.TrimSpace(out.String()); got != "2" {
		t.Errorf("count = %q, want 2", got)
	}
}
