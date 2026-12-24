// Package ghapi is gitts' thin wrapper over go-gh's REST client. It owns the
// things the poller needs: conditional requests (ETag / If-Modified-Since),
// X-Poll-Interval, rate-limit awareness, exponential backoff with jitter and
// Link-header pagination. It never logs a token.
package ghapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"
)

// Client talks to the GitHub REST API for one host.
type Client struct {
	host string // github.com or the GHE host, bare
	rest *api.RESTClient
	log  *slog.Logger
}

// Options configures a Client.
type Options struct {
	// Host is github.com or a GHE host. Empty means github.com.
	Host string
	// Log receives request summaries (method, path, status, cache hit) and
	// never a token. Nil means no logging.
	Log *slog.Logger
	// Token overrides the token lookup. Empty means: GH_TOKEN/GITHUB_TOKEN,
	// then gh's config file, then gh's keyring (go-gh's documented order).
	Token string
	// Transport overrides the HTTP transport. Tests point it at a fake
	// server; nil means http.DefaultTransport.
	Transport http.RoundTripper
	// APIURL redirects every request to this base URL. It exists for tests
	// and for running against a local mock; empty (the normal case) talks to
	// the real API for Host. The GITTS_API_URL environment variable sets it.
	APIURL string
	// Timeout bounds a single request. Zero means go-gh's default (none):
	// callers pass a context deadline instead.
	Timeout time.Duration
}

// New builds a Client, resolving the token from the environment or gh's
// configuration when opts.Token is empty.
func New(opts Options) (*Client, error) {
	host := opts.Host
	if host == "" {
		host = "github.com"
	}

	token := opts.Token
	tokenSource := "options"
	if token == "" {
		var source string
		token, source = auth.TokenForHost(host)
		tokenSource = source
		if token == "" {
			return nil, fmt.Errorf(
				"no GitHub token found for %s (source %q): run `gh auth login`, or set GH_TOKEN with the notifications scope",
				host, source)
		}
	}

	base := opts.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	if apiURL := apiURLOverride(opts.APIURL); apiURL != "" {
		base = &rewriteTransport{to: apiURL, base: base}
	}
	rest, err := api.NewRESTClient(api.ClientOptions{
		Host:      host,
		AuthToken: token,
		// The conditional transport sits innermost, so it sees the auth
		// headers go-gh adds and only touches If-None-Match /
		// If-Modified-Since.
		Transport: &conditionalTransport{base: base, log: opts.Log, host: host, source: tokenSource},
		Timeout:   opts.Timeout,
	})
	if err != nil {
		return nil, fmt.Errorf("build GitHub REST client for %s: %w", host, err)
	}

	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	return &Client{host: host, rest: rest, log: log}, nil
}

// Host returns the configured host (github.com or the GHE host).
func (c *Client) Host() string { return c.host }

// conditionalTransport adds per-request conditional headers. go-gh's REST
// client has no per-request header API, so the values travel in the request
// context (see withConditional) and this transport applies them.
type conditionalTransport struct {
	base   http.RoundTripper
	log    *slog.Logger
	host   string
	source string // where the token came from, for doctor (never the token)
}

type conditionalKey struct{}

// Conditional holds the validators for a conditional request.
type Conditional struct {
	ETag         string
	LastModified string
}

// withConditional attaches conditional-request headers to ctx.
func withConditional(ctx context.Context, c Conditional) context.Context {
	return context.WithValue(ctx, conditionalKey{}, c)
}

func (t *conditionalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Clone before touching headers: the request may be shared by a retry.
	clone := req.Clone(req.Context())

	c, _ := clone.Context().Value(conditionalKey{}).(Conditional)
	conditional := false
	if c.ETag != "" {
		clone.Header.Set("If-None-Match", c.ETag)
		conditional = true
	}
	if c.LastModified != "" {
		clone.Header.Set("If-Modified-Since", c.LastModified)
		conditional = true
	}

	resp, err := t.base.RoundTrip(clone)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if t.log != nil {
		// Method, path, status and whether the request was conditional.
		// Headers are deliberately not logged: they carry the token.
		t.log.Debug("github",
			"method", clone.Method,
			"path", clone.URL.Path,
			"status", status,
			"conditional", conditional,
			"err", errString(err),
		)
	}
	return resp, err
}

// errString renders an error for a log attribute without allocating when nil.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// apiURLOverride resolves the API redirect: an explicit option wins, then the
// GITTS_API_URL environment variable. Empty means "the real API".
func apiURLOverride(fromOptions string) string {
	if fromOptions != "" {
		return fromOptions
	}
	return os.Getenv("GITTS_API_URL")
}

// rewriteTransport redirects requests to a different base URL while keeping
// the path and query intact, so a fake server sees exactly the URL the real
// API would have. It is only installed when an API redirect is configured.
type rewriteTransport struct {
	to   string
	base http.RoundTripper
}

func (rt *rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u, err := url.Parse(rt.to)
	if err != nil {
		return nil, fmt.Errorf("parse API redirect %q: %w", rt.to, err)
	}
	clone.URL.Scheme = u.Scheme
	clone.URL.Host = u.Host
	if prefix := strings.TrimSuffix(u.Path, "/"); prefix != "" {
		clone.URL.Path = prefix + clone.URL.Path
	}
	return rt.base.RoundTrip(clone)
}
