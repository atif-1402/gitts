package ghapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// MarkThreadRead marks a notification thread as read. This is the API call
// behind the "Mark read" button on a card, so it must really happen (section
// 6): GitHub's endpoint is PATCH /notifications/threads/{thread_id} with
// {"read": true}, and a success is 204/205 with no body.
func (c *Client) MarkThreadRead(ctx context.Context, threadID string) error {
	if strings.TrimSpace(threadID) == "" {
		return fmt.Errorf("mark read: empty thread id")
	}
	path := "notifications/threads/" + url.PathEscape(threadID)
	err := c.rest.DoWithContext(ctx, http.MethodPatch, path, strings.NewReader(`{"read":true}`), nil)
	if err != nil {
		return classify(err, path)
	}
	c.log.Debug("github", "method", "PATCH", "path", "/"+path, "status", 204)
	return nil
}

// MarkThreadDone marks a notification thread as done on GitHub. This is the
// real "Done" action (not just local state): DELETE /notifications/threads/{id}.
func (c *Client) MarkThreadDone(ctx context.Context, threadID string) error {
	if strings.TrimSpace(threadID) == "" {
		return fmt.Errorf("mark done: empty thread id")
	}
	path := "notifications/threads/" + url.PathEscape(threadID)
	resp, err := c.rest.RequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return classify(err, path)
	}
	_ = resp.Body.Close()
	c.log.Debug("github", "method", "DELETE", "path", "/"+path, "status", resp.StatusCode)
	return nil
}

// UnsubscribeThread removes the subscription for a thread:
// DELETE /notifications/threads/{id}/subscription.
func (c *Client) UnsubscribeThread(ctx context.Context, threadID string) error {
	if strings.TrimSpace(threadID) == "" {
		return fmt.Errorf("unsubscribe: empty thread id")
	}
	path := "notifications/threads/" + url.PathEscape(threadID) + "/subscription"
	resp, err := c.rest.RequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return classify(err, path)
	}
	_ = resp.Body.Close()
	c.log.Debug("github", "method", "DELETE", "path", "/"+path, "status", resp.StatusCode)
	return nil
}

// htmlURLResponse is the fragment of a GitHub object we need when a deep link
// cannot be derived from the notification alone (a release id, section 7).
type htmlURLResponse struct {
	HTMLURL string `json:"html_url"`
}

// ResolveHTMLURL fetches an API object and returns its html_url. It is the
// lazy fallback for notifications whose subject URL identifies an id rather
// than a page (releases); the caller caches the answer.
func (c *Client) ResolveHTMLURL(ctx context.Context, apiURL string) (string, error) {
	if apiURL == "" {
		return "", fmt.Errorf("resolve html_url: empty API URL")
	}
	u, err := url.Parse(apiURL)
	if err != nil || u.Scheme != "https" {
		return "", fmt.Errorf("resolve html_url: %q is not an https URL", apiURL)
	}
	// Absolute URLs pass through go-gh untouched (and relative ones join the
	// API host), so hand it the path with query, never a leading slash.
	path := strings.TrimPrefix(u.Path, "/")
	if u.RawQuery != "" {
		path += "?" + u.RawQuery
	}

	resp, err := c.rest.RequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", classify(err, path)
	}
	defer func() { _ = resp.Body.Close() }()

	var out htmlURLResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("decode GET %s: %w", path, err)
	}
	if out.HTMLURL == "" {
		return "", fmt.Errorf("GET %s: no html_url in the response", path)
	}
	return out.HTMLURL, nil
}

// URLCache is a small, bounded, TTL cache for resolved deep links, so
// clicking the same release twice does not hit the API twice (section 7).
type URLCache struct {
	ttl time.Duration
	mu  sync.Mutex
	m   map[string]urlCacheEntry
}

type urlCacheEntry struct {
	url       string
	expiresAt time.Time
}

// NewURLCache builds a cache whose entries live for ttl. A non-positive ttl
// disables caching.
func NewURLCache(ttl time.Duration) *URLCache {
	return &URLCache{ttl: ttl, m: map[string]urlCacheEntry{}}
}

// Get returns a cached URL, or "" when it is absent or expired.
func (c *URLCache) Get(key string) string {
	if c == nil || c.ttl <= 0 {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(c.m, key)
		return ""
	}
	return e.url
}

// Set stores a URL. It evicts expired entries first and then, if the cache
// has grown past its bound, the oldest ones, so it can never grow without
// limit in a long-lived daemon.
func (c *URLCache) Set(key, value string) {
	if c == nil || c.ttl <= 0 || value == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, e := range c.m {
		if now.After(e.expiresAt) {
			delete(c.m, k)
		}
	}
	const maxEntries = 256
	if len(c.m) >= maxEntries {
		// Drop an arbitrary quarter: cheap, and good enough for a cache of
		// deep links a human clicked.
		doomed := maxEntries / 4
		for k := range c.m {
			delete(c.m, k)
			if doomed--; doomed <= 0 {
				break
			}
		}
	}
	c.m[key] = urlCacheEntry{url: value, expiresAt: now.Add(c.ttl)}
}
