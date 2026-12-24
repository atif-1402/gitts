package ghapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/sanitize"
	"github.com/atif-1402/gitts/internal/urlmap"
)

// Notification is one element of GET /notifications. Only the fields gitts
// uses: small structs, not a full API SDK (section 4).
type Notification struct {
	ID              string    `json:"id"`
	Unread          bool      `json:"unread"`
	Reason          string    `json:"reason"`
	UpdatedAt       time.Time `json:"updated_at"`
	LastReadAt      time.Time `json:"last_read_at"`
	URL             string    `json:"url"`
	SubscriptionURL string    `json:"subscription_url"`
	Subject         Subject   `json:"subject"`
	Repository      Repo      `json:"repository"`
}

// Subject describes what the notification is about. URL is null for
// discussions, which is why urlmap has a fallback for them.
type Subject struct {
	Title            string `json:"title"`
	URL              string `json:"url"`
	LatestCommentURL string `json:"latest_comment_url"`
	Type             string `json:"type"`
}

// Repo is the repository half of a notification.
type Repo struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	HTMLURL  string `json:"html_url"`
	Private  bool   `json:"private"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// ListOptions are the knobs of GET /notifications.
type ListOptions struct {
	// All includes read notifications when true (the TUI history view).
	All bool
	// PerPage is capped at 50 by GitHub; 0 means 50.
	PerPage int
	// Since only returns notifications updated after this time.
	Since time.Time
	// ETag and LastModified make the request conditional: a 304 costs no
	// rate limit (section 3).
	ETag         string
	LastModified string
	// Page is a full URL taken from a previous Link header (rel="next").
	Page string
}

// NotificationsPage is one page of results plus the response metadata the
// poller needs to schedule the next poll.
type NotificationsPage struct {
	Items        []Notification
	NotModified  bool
	PollInterval time.Duration // X-Poll-Interval, 0 when absent
	ETag         string
	LastModified string
	RateLimit    RateLimit
	NextPage     string // rel="next", empty on the last page
	StatusCode   int
}

// NotModifiedError is a 304. It carries the response headers because
// X-Poll-Interval and the rate-limit budget come with them.
type NotModifiedError struct {
	Headers http.Header
}

func (e *NotModifiedError) Error() string { return "not modified (304)" }

// AuthError means GitHub rejected the token (401). It carries the fix.
type AuthError struct {
	Message string
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("GitHub rejected the token (401): %s — run `gh auth refresh -s notifications`", e.Message)
}

// ListNotifications fetches one page of the inbox. A 304 is not an error: it
// comes back as a page with NotModified set.
func (c *Client) ListNotifications(ctx context.Context, opts ListOptions) (*NotificationsPage, error) {
	path := opts.Page
	if path == "" {
		path = notificationsPath(opts)
	}

	ctx = withConditional(ctx, Conditional{ETag: opts.ETag, LastModified: opts.LastModified})
	resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		// classify() turns go-gh's HTTPError into our typed errors, so the
		// 304 check has to happen after it, not before.
		err = classify(err, path)
		var notModified *NotModifiedError
		if errors.As(err, &notModified) {
			return &NotificationsPage{
				NotModified:  true,
				PollInterval: pollIntervalFrom(notModified.Headers, 0),
				RateLimit:    rateLimitFrom(notModified.Headers),
				StatusCode:   http.StatusNotModified,
			}, nil
		}
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var items []Notification
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, fmt.Errorf("decode GET %s: %w", path, err)
	}

	return &NotificationsPage{
		Items:        items,
		PollInterval: pollIntervalFrom(resp.Header, 0),
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
		RateLimit:    rateLimitFrom(resp.Header),
		NextPage:     nextLink(resp.Header.Get("Link")),
		StatusCode:   resp.StatusCode,
	}, nil
}

// notificationsPath builds the inbox path with its query string. The path has
// no leading slash: go-gh's base URL already ends in one ("https://api.github.com/"),
// and a doubled slash 404s on the real API.
func notificationsPath(opts ListOptions) string {
	perPage := opts.PerPage
	if perPage <= 0 || perPage > 50 {
		perPage = 50 // GitHub's maximum (section 3)
	}
	q := url.Values{}
	q.Set("per_page", strconv.Itoa(perPage))
	if opts.All {
		q.Set("all", "true")
	}
	if !opts.Since.IsZero() {
		q.Set("since", opts.Since.UTC().Format(time.RFC3339))
	}
	return "notifications?" + q.Encode()
}

// classify turns a go-gh HTTP error into something gitts can act on.
func classify(err error, path string) error {
	var he *api.HTTPError
	if !errors.As(err, &he) {
		return fmt.Errorf("GET %s: %w", path, err)
	}
	switch he.StatusCode {
	case http.StatusNotModified:
		return &NotModifiedError{Headers: he.Headers}
	case http.StatusUnauthorized:
		return &AuthError{Message: he.Message}
	case http.StatusForbidden, http.StatusTooManyRequests:
		return rateLimitError(he.StatusCode, he.Message, he.Headers)
	default:
		return fmt.Errorf("GET %s: HTTP %d: %w", path, he.StatusCode, err)
	}
}

// nextLink extracts rel="next" from a Link header, or "" when absent.
func nextLink(link string) string {
	for _, part := range strings.Split(link, ",") {
		part = strings.TrimSpace(part)
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		start := strings.Index(part, "<")
		end := strings.Index(part, ">")
		if start >= 0 && end > start {
			return part[start+1 : end]
		}
	}
	return ""
}

// ToItem converts one API notification into a normalised, sanitised
// model.Item. Every GitHub-sourced string is cleaned here, once, at the trust
// boundary (section 2).
func ToItem(n Notification, host string) model.Item {
	kind := model.KindFromSubject(n.Subject.Type)
	repo := strings.TrimSpace(n.Repository.FullName)
	if repo == "" && n.Repository.Owner.Login != "" && n.Repository.Name != "" {
		repo = n.Repository.Owner.Login + "/" + n.Repository.Name
	}

	item := model.Item{
		Key:       model.InboxKey(n.ID, n.UpdatedAt),
		Source:    model.SourceInbox,
		ThreadID:  n.ID,
		Kind:      kind,
		Repo:      sanitize.Line(repo),
		Title:     sanitize.Line(n.Subject.Title),
		Reason:    sanitize.Line(n.Reason),
		APIURL:    n.Subject.URL,
		UpdatedAt: n.UpdatedAt,
		Unread:    n.Unread,
		Number:    numberFromAPIURL(n.Subject.URL, kind),
	}
	item.WebURL = urlmap.Resolve(urlmap.Input{
		Host:             host,
		Kind:             kind,
		APIURL:           n.Subject.URL,
		LatestCommentURL: n.Subject.LatestCommentURL,
		Reason:           n.Reason,
		Title:            n.Subject.Title,
		Repo:             repo,
	})
	return item
}

// numberFromAPIURL pulls the pull-request or issue number out of an API URL:
// .../pulls/12 or .../issues/12. It is 0 for everything else.
func numberFromAPIURL(apiURL string, kind model.Kind) int {
	if kind != model.KindPullRequest && kind != model.KindIssue {
		return 0
	}
	u, err := url.Parse(apiURL)
	if err != nil {
		return 0
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 4 {
		return 0
	}
	last := segs[len(segs)-1]
	n, err := strconv.Atoi(last)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
