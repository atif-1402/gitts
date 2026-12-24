package ghapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type gqlRewriteTransport struct {
	base string
}

func (t *gqlRewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	req.URL.Scheme = "http"
	req.URL.Host = strings.TrimPrefix(t.base, "http://")
	req.Host = req.URL.Host
	req.RequestURI = ""
	return http.DefaultTransport.RoundTrip(req)
}

func newTestGQL(t *testing.T, handler http.HandlerFunc) (*GQLClient, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c, err := NewGraphQLClient(Options{
		Host:      "github.com",
		Token:     "test-token",
		Transport: &gqlRewriteTransport{base: srv.URL},
	})
	if err != nil {
		t.Fatalf("NewGraphQLClient: %v", err)
	}
	return c, srv
}

func gqlResponse(body string, status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestMyPRsGraphQL(t *testing.T) {
	success := `{"data":{"search":{"nodes":[{"number":12,"title":"Fix thing","url":"https://github.com/o/r/pull/12","updatedAt":"2026-01-02T03:04:05Z","state":"MERGED","isDraft":false,"reviewDecision":"APPROVED","comments":{"totalCount":3},"latestReviews":{"nodes":[{"state":"APPROVED","author":{"login":"alice"}}]},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]},"repository":{"nameWithOwner":"o/r"}}]}}}`
	t.Run("success", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(success, 200))
		items, err := c.MyPRs(context.Background())
		if err != nil {
			t.Fatalf("MyPRs: %v", err)
		}
		if len(items) != 1 {
			t.Fatalf("len=%d", len(items))
		}
		it := items[0]
		if it.Item.Number != 12 || it.Item.Repo != "o/r" || it.Actor != "alice" || it.CIStatus != "success" || it.ReviewDecision != "APPROVED" || it.CommentCount != 3 {
			t.Fatalf("item=%+v", it)
		}
		if it.Item.Title != "Fix thing" || it.Item.Reason != "authored" || it.State != "merged" || it.Item.Unread {
			t.Fatalf("title/reason/state/unread: %+v", it.Item)
		}
	})
	t.Run("empty", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"data":{"search":{"nodes":[]}}}`, 200))
		items, err := c.MyPRs(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 0 {
			t.Fatalf("len=%d", len(items))
		}
	})
	t.Run("partial_errors", func(t *testing.T) {
		body := `{"data":{"search":{"nodes":[]}},"errors":[{"message":"something went wrong"}]}`
		c, _ := newTestGQL(t, gqlResponse(body, 200))
		_, err := c.MyPRs(context.Background())
		_ = err // partial GraphQL error: no panic/crash
	})
	t.Run("rate_limit_403", func(t *testing.T) {
		c, _ := newTestGQL(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1735689600")
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		})
		_, err := c.MyPRs(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("server_5xx", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"message":"oops"}`, 502))
		_, err := c.MyPRs(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("malformed_json", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{not json`, 200))
		_, err := c.MyPRs(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestReviewRequestsGraphQL(t *testing.T) {
	success := `{"data":{"search":{"nodes":[{"number":9,"title":"Review me","url":"https://github.com/o/r/pull/9","updatedAt":"2026-01-02T03:04:05Z","state":"OPEN","isDraft":false,"reviewDecision":"REVIEW_REQUIRED","comments":{"totalCount":1},"latestReviews":{"nodes":[]},"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"PENDING"}}}]},"repository":{"nameWithOwner":"o/r"}}]}}}`
	t.Run("success", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(success, 200))
		items, err := c.ReviewRequests(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 1 || items[0].Item.Number != 9 || items[0].Item.Reason != "review_requested" {
			t.Fatalf("items=%+v", items)
		}
		if items[0].CIStatus != "pending" {
			t.Fatalf("ci=%q", items[0].CIStatus)
		}
	})
	t.Run("empty", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"data":{"search":{"nodes":[]}}}`, 200))
		items, err := c.ReviewRequests(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 0 {
			t.Fatalf("len=%d", len(items))
		}
	})
	t.Run("partial_errors", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"data":{"search":{"nodes":[]}},"errors":[{"message":"bad"}]}`, 200))
		_, err := c.ReviewRequests(context.Background())
		_ = err
	})
	t.Run("rate_limit_403", func(t *testing.T) {
		c, _ := newTestGQL(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1735689600")
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		})
		_, err := c.ReviewRequests(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("server_5xx", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"message":"oops"}`, 500))
		_, err := c.ReviewRequests(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("malformed_json", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{`, 200))
		_, err := c.ReviewRequests(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestMyIssuesGraphQL(t *testing.T) {
	success := `{"data":{"search":{"nodes":[{"number":7,"title":"Bug","url":"https://github.com/o/r/issues/7","updatedAt":"2026-01-02T03:04:05Z","state":"OPEN","comments":{"totalCount":2},"repository":{"nameWithOwner":"o/r"}}]}}}`
	empty := `{"data":{"search":{"nodes":[]}}}`
	t.Run("success_authored_and_assigned_dedup", func(t *testing.T) {
		call := 0
		c, _ := newTestGQL(t, func(w http.ResponseWriter, r *http.Request) {
			call++
			w.Header().Set("Content-Type", "application/json")
			// first call = authored, second = assigned returns same issue
			if call == 1 {
				_, _ = w.Write([]byte(success))
				return
			}
			_, _ = w.Write([]byte(success))
			_ = r
		})
		items, err := c.MyIssues(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 1 || items[0].Item.Number != 7 || items[0].Item.Reason != "authored" {
			t.Fatalf("items=%+v", items)
		}
		if items[0].Item.Unread {
			t.Fatalf("watched issue should not be unread")
		}
	})
	t.Run("empty", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(empty, 200))
		items, err := c.MyIssues(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 0 {
			t.Fatalf("len=%d", len(items))
		}
	})
	t.Run("partial_errors", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"data":{"search":{"nodes":[]}},"errors":[{"message":"x"}]}`, 200))
		_, err := c.MyIssues(context.Background())
		_ = err
	})
	t.Run("rate_limit_403", func(t *testing.T) {
		c, _ := newTestGQL(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1735689600")
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		})
		_, err := c.MyIssues(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("server_5xx", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`oops`, 503))
		_, err := c.MyIssues(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("malformed_json", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{bad`, 200))
		_, err := c.MyIssues(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestMyDiscussionsGraphQL(t *testing.T) {
	success := `{"data":{"viewer":{"repositoryDiscussions":{"nodes":[{"number":3,"title":"Help","url":"https://github.com/o/r/discussions/3","updatedAt":"2026-01-02T03:04:05Z","comments":{"totalCount":4},"answer":{"id":"A1"},"repository":{"nameWithOwner":"o/r"}}]}}}}`
	t.Run("success", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(success, 200))
		items, err := c.MyDiscussions(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 1 || items[0].Item.Number != 3 || items[0].AnswerID != "A1" || items[0].CommentCount != 4 {
			t.Fatalf("items=%+v", items)
		}
		if items[0].Item.Unread {
			t.Fatalf("watched discussion should not be unread")
		}
	})
	t.Run("empty", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"data":{"viewer":{"repositoryDiscussions":{"nodes":[]}}}}`, 200))
		items, err := c.MyDiscussions(context.Background())
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if len(items) != 0 {
			t.Fatalf("len=%d", len(items))
		}
	})
	t.Run("partial_errors", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`{"data":{"viewer":{"repositoryDiscussions":{"nodes":[]}}},"errors":[{"message":"x"}]}`, 200))
		_, err := c.MyDiscussions(context.Background())
		_ = err
	})
	t.Run("rate_limit_403", func(t *testing.T) {
		c, _ := newTestGQL(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1735689600")
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		})
		_, err := c.MyDiscussions(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("server_5xx", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`oops`, 502))
		_, err := c.MyDiscussions(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("malformed_json", func(t *testing.T) {
		c, _ := newTestGQL(t, gqlResponse(`%`, 200))
		_, err := c.MyDiscussions(context.Background())
		if err == nil {
			t.Fatal("expected error")
		}
	})
}
