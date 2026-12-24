package ghapi

import (
	"context"
	"os"
	"testing"
	"time"
)

func liveGQL(t *testing.T) *GQLClient {
	t.Helper()
	if os.Getenv("GITTS_LIVE") != "1" {
		t.Skip("set GITTS_LIVE=1 to run against the real GitHub API")
	}
	gql, err := NewGraphQLClient(Options{Host: "github.com"})
	if err != nil {
		t.Fatalf("NewGraphQLClient: %v", err)
	}
	return gql
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func logWatched(t *testing.T, name string, items []WatchedItem) {
	t.Helper()
	t.Logf("%s count=%d", name, len(items))
	if len(items) == 0 {
		return
	}
	it := items[0]
	t.Logf("%s sample: source=%s kind=%s repo=%s number=%d state=%s reason=%s actor=%s ci=%s review=%s comments=%d answer=%v unread=%v title=%q url_present=%v",
		name, it.Item.Source, it.Item.Kind, it.Item.Repo, it.Item.Number, it.State, it.Item.Reason, it.Actor, it.CIStatus, it.ReviewDecision, it.CommentCount, it.AnswerID != "", it.Item.Unread, trunc(it.Item.Title, 60), it.Item.WebURL != "")
}

func TestLiveGraphQLMyPRs(t *testing.T) {
	gql := liveGQL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	items, err := gql.MyPRs(ctx)
	if err != nil {
		t.Fatalf("MyPRs: %v", err)
	}
	logWatched(t, "my_prs", items)
}

func TestLiveGraphQLReviewRequests(t *testing.T) {
	gql := liveGQL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	items, err := gql.ReviewRequests(ctx)
	if err != nil {
		t.Fatalf("ReviewRequests: %v", err)
	}
	logWatched(t, "review_requests", items)
}

func TestLiveGraphQLMyIssues(t *testing.T) {
	gql := liveGQL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	items, err := gql.MyIssues(ctx)
	if err != nil {
		t.Fatalf("MyIssues: %v", err)
	}
	logWatched(t, "my_issues", items)
}

func TestLiveGraphQLMyDiscussions(t *testing.T) {
	gql := liveGQL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	items, err := gql.MyDiscussions(ctx)
	if err != nil {
		t.Fatalf("MyDiscussions: %v", err)
	}
	logWatched(t, "my_discussions", items)
}
