package ghapi

import (
	"strings"
	"testing"
	"time"

	"github.com/atif-1402/gitts/internal/model"
)

func TestToItemIssue(t *testing.T) {
	updated := time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)
	n := Notification{
		ID:        "111",
		Unread:    true,
		Reason:    "mention",
		UpdatedAt: updated,
		Subject: Subject{
			Title:            "Fix \x1b[31mthe\x1b[0m <flaky> test",
			URL:              "https://api.github.com/repos/o/r/issues/7",
			LatestCommentURL: "https://api.github.com/repos/o/r/issues/comments/991",
			Type:             "Issue",
		},
		Repository: Repo{FullName: "o/r", Name: "r", Owner: struct {
			Login string `json:"login"`
		}{Login: "o"}},
	}

	item := ToItem(n, "github.com")

	if item.Key != model.InboxKey("111", updated) {
		t.Errorf("Key = %q", item.Key)
	}
	if item.Source != model.SourceInbox {
		t.Errorf("Source = %q", item.Source)
	}
	if item.ThreadID != "111" {
		t.Errorf("ThreadID = %q", item.ThreadID)
	}
	if item.Kind != model.KindIssue {
		t.Errorf("Kind = %q", item.Kind)
	}
	if item.Repo != "o/r" {
		t.Errorf("Repo = %q", item.Repo)
	}
	if item.Number != 7 {
		t.Errorf("Number = %d, want 7", item.Number)
	}
	if item.Reason != "mention" {
		t.Errorf("Reason = %q", item.Reason)
	}
	if !item.Unread {
		t.Error("Unread = false")
	}
	if !item.UpdatedAt.Equal(updated) {
		t.Errorf("UpdatedAt = %v", item.UpdatedAt)
	}

	// The title must arrive clean: no escapes, no markup.
	if strings.ContainsRune(item.Title, '\x1b') {
		t.Errorf("Title still contains ESC: %q", item.Title)
	}
	if item.Title != "Fix the <flaky> test" {
		t.Errorf("Title = %q, want %q", item.Title, "Fix the <flaky> test")
	}

	// The web URL must be the deep link, anchor and all.
	if want := "https://github.com/o/r/issues/7#issuecomment-991"; item.WebURL != want {
		t.Errorf("WebURL = %q, want %q", item.WebURL, want)
	}
}

func TestToItemPullRequestNumber(t *testing.T) {
	n := Notification{
		ID:     "222",
		Reason: "review_requested",
		Subject: Subject{
			Title: "Add the widget",
			URL:   "https://api.github.com/repos/acme/widget/pulls/42",
			Type:  "PullRequest",
		},
		Repository: Repo{FullName: "acme/widget"},
	}
	item := ToItem(n, "github.com")
	if item.Kind != model.KindPullRequest {
		t.Errorf("Kind = %q", item.Kind)
	}
	if item.Number != 42 {
		t.Errorf("Number = %d, want 42", item.Number)
	}
	if want := "https://github.com/acme/widget/pull/42"; item.WebURL != want {
		t.Errorf("WebURL = %q, want %q", item.WebURL, want)
	}
}

func TestToItemRepoFallsBackToOwnerSlashName(t *testing.T) {
	n := Notification{
		ID:      "1",
		Subject: Subject{Title: "t", URL: "https://api.github.com/repos/o/r/issues/1", Type: "Issue"},
		Repository: Repo{Name: "r", Owner: struct {
			Login string `json:"login"`
		}{Login: "o"}},
	}
	item := ToItem(n, "github.com")
	if item.Repo != "o/r" {
		t.Errorf("Repo = %q, want o/r", item.Repo)
	}
}

func TestToItemKinds(t *testing.T) {
	tests := []struct {
		name     string
		subject  Subject
		wantKind model.Kind
		wantURL  string
		wantNum  int
	}{
		{
			name:     "discussion has no API URL",
			subject:  Subject{Title: "How do I?", Type: "Discussion"},
			wantKind: model.KindDiscussion,
			wantURL:  "https://github.com/o/r/discussions?discussions_q=How+do+I%3F",
		},
		{
			name:     "release defers to the network",
			subject:  Subject{Title: "v1.0", URL: "https://api.github.com/repos/o/r/releases/99", Type: "Release"},
			wantKind: model.KindRelease,
			wantURL:  "",
		},
		{
			name:     "commit",
			subject:  Subject{Title: "bump", URL: "https://api.github.com/repos/o/r/commits/abc123", Type: "Commit"},
			wantKind: model.KindCommit,
			wantURL:  "https://github.com/o/r/commit/abc123",
		},
		{
			name:     "invitation",
			subject:  Subject{Title: "Join acme", URL: "https://api.github.com/repos/o/r/invitations/3", Type: "RepositoryInvitation"},
			wantKind: model.KindInvitation,
			wantURL:  "https://github.com/o/r/invitations",
		},
		{
			name:     "unknown subject type degrades to other",
			subject:  Subject{Title: "Something", URL: "https://api.github.com/repos/o/r/things/1", Type: "Wibble"},
			wantKind: model.KindOther,
			wantURL:  "https://github.com/o/r",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n := Notification{ID: "1", Subject: tt.subject, Repository: Repo{FullName: "o/r"}}
			item := ToItem(n, "github.com")
			if item.Kind != tt.wantKind {
				t.Errorf("Kind = %q, want %q", item.Kind, tt.wantKind)
			}
			if item.WebURL != tt.wantURL {
				t.Errorf("WebURL = %q, want %q", item.WebURL, tt.wantURL)
			}
			if item.Number != tt.wantNum {
				t.Errorf("Number = %d, want %d", item.Number, tt.wantNum)
			}
		})
	}
}

// TestToItemNeverEmitsDangerousStrings is the trust-boundary test: hostile
// titles, repos and reasons must come out printable.
func TestToItemNeverEmitsDangerousStrings(t *testing.T) {
	n := Notification{
		ID:     "1",
		Reason: "mention\x1b[2J",
		Subject: Subject{
			Title: "rm -rf /\x07\x1b]52;c;cm91dGU=\x07",
			URL:   "https://api.github.com/repos/o/r/issues/1",
			Type:  "Issue",
		},
		Repository: Repo{FullName: "o/r"},
	}
	item := ToItem(n, "github.com")
	for name, s := range map[string]string{"Title": item.Title, "Reason": item.Reason, "Repo": item.Repo, "WebURL": item.WebURL} {
		if strings.ContainsRune(s, '\x1b') {
			t.Errorf("%s contains ESC: %q", name, s)
		}
		if strings.ContainsRune(s, '\x07') {
			t.Errorf("%s contains BEL: %q", name, s)
		}
	}
}
