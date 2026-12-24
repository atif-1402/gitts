// Package urlmap maps GitHub API URLs to the web URL a human actually wants
// to click. It is pure (no network, no state) so it can be tested exhaustively;
// the two cases that genuinely need the network (release ids) return "" and
// are resolved lazily by the caller.
package urlmap

import (
	"net/url"
	"strings"

	"github.com/atif-1402/gitts/internal/model"
)

// Input carries everything Resolve needs. It mirrors the fields of model.Item
// that the mapping depends on, so tests can build one without a whole item.
type Input struct {
	Host             string     // github.com or the GHE host, bare (no scheme)
	Kind             model.Kind // drives the discussion fallback
	WebURL           string     // already resolved, when known
	APIURL           string     // subject.url, an API URL (may be empty)
	LatestCommentURL string     // subject.latest_comment_url, may be empty
	Reason           string     // notification reason, drives comment anchors
	Title            string     // subject.title, used for the discussion fallback
	Repo             string     // owner/name, the last-resort target
}

// Reasons that mean "this notification is about a specific comment", so the
// deep link should land on that comment rather than the thread top.
var commentReasons = map[string]bool{
	"mention":    true,
	"comment":    true,
	"author":     true,
	"subscribed": true,
}

// Resolve maps an item to the URL that should open in a browser.
//
// It returns "" only when the mapping needs a network round-trip: a release
// notification carries a release id, not an html_url. The caller fetches the
// real html_url and calls Resolve again with Input.WebURL set. Everything else
// resolves to a valid https URL, falling back to the repository home.
func Resolve(in Input) string {
	// A known-good web URL always wins.
	if in.WebURL != "" && Allowed(in.WebURL, in.Host) {
		return in.WebURL
	}

	base := WebBase(in.Host)

	path, ok := apiPath(in.APIURL, in.Host)
	if !ok {
		// No usable API URL. A discussion carries no API URL at all (its
		// subject.url is null), so it falls back to a title search; anything
		// else goes to the repository home.
		if in.Kind == model.KindDiscussion && in.Repo != "" && in.Title != "" {
			return discussionSearch(base, in.Repo, in.Title)
		}
		return fallback(base, in.Repo)
	}

	segs := strings.Split(strings.Trim(path, "/"), "/")
	if len(segs) < 4 || segs[0] != "repos" {
		return fallback(base, in.Repo)
	}
	owner, repo := segs[1], segs[2]
	home := base + "/" + owner + "/" + repo
	thread := "" // the thread top, when this URL identifies one

	switch segs[3] {
	case "pulls":
		if len(segs) >= 5 && isNumeric(segs[4]) {
			thread = home + "/pull/" + segs[4]
		}
	case "issues":
		switch {
		case len(segs) >= 6 && segs[4] == "comments" && isNumeric(segs[5]):
			// A bare comment URL: the issue number is not in it, so there is
			// nothing better than the repository home.
			return home
		case len(segs) >= 5 && isNumeric(segs[4]):
			thread = home + "/issues/" + segs[4]
		}
	case "commits":
		if len(segs) >= 5 {
			return home + "/commit/" + segs[4]
		}
	case "releases":
		// Release ids only resolve through the API (section 7).
		return ""
	case "invitations":
		return home + "/invitations"
	case "vulnerability-alerts", "security":
		return home + "/security"
	case "actions":
		// /repos/O/R/actions/runs/ID links straight to the run.
		if len(segs) >= 6 && segs[4] == "runs" {
			return home + "/actions/runs/" + segs[5]
		}
		return home + "/actions"
	case "check-suites", "check-runs":
		return home + "/actions"
	}

	if thread == "" {
		return fallback(base, owner+"/"+repo)
	}
	return thread + anchor(in, thread)
}

// Allowed reports whether a URL may be opened: https only, and the host must
// be github.com or the configured GHE host (section 2, security).
func Allowed(webURL, host string) bool {
	u, err := url.Parse(webURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return false
	}
	if host == "" {
		host = "github.com"
	}
	return strings.EqualFold(u.Hostname(), host) || strings.EqualFold(u.Hostname(), "github.com")
}

// WebBase returns the web root for a host: "https://github.com" for the
// default, "https://ghe.example.com" for an enterprise host.
func WebBase(host string) string {
	if host == "" || strings.EqualFold(host, "github.com") {
		return "https://github.com"
	}
	return "https://" + host
}

// apiPath extracts the API path from an API URL, but only when the URL really
// targets GitHub (api.github.com or <host>/api/v3). Anything else is refused
// so a hostile subject.url cannot steer us into building a link.
func apiPath(apiURL, host string) (string, bool) {
	if apiURL == "" {
		return "", false
	}
	u, err := url.Parse(apiURL)
	if err != nil || u.Scheme != "https" {
		return "", false
	}
	hostname := strings.ToLower(u.Hostname())
	apiHost := "api.github.com"
	if host != "" && !strings.EqualFold(host, "github.com") {
		apiHost = strings.ToLower(host)
	}
	switch {
	case hostname == apiHost && apiHost != "api.github.com":
		// Enterprise: https://ghe.example.com/api/v3/...
		return strings.TrimPrefix(u.Path, "/api/v3"), true
	case hostname == apiHost:
		return u.Path, true
	default:
		return "", false
	}
}

// anchor returns "#issuecomment-123" / "#discussion_r45" for the notification's
// latest comment when the reason says the notification is about that comment.
// thread must be a pull or issue page; anything else gets no anchor.
func anchor(in Input, thread string) string {
	if in.LatestCommentURL == "" || !commentReasons[in.Reason] {
		return ""
	}
	if !strings.Contains(thread, "/pull/") && !strings.Contains(thread, "/issues/") {
		return ""
	}
	u, err := url.Parse(in.LatestCommentURL)
	if err != nil || u.Scheme != "https" {
		return ""
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	// .../repos/O/R/issues/comments/ID and .../repos/O/R/pulls/comments/ID
	for i := 0; i+1 < len(segs); i++ {
		if segs[i] == "comments" && isNumeric(segs[i+1]) {
			if i >= 2 && segs[i-1] == "pulls" {
				return "#discussion_r" + segs[i+1]
			}
			return "#issuecomment-" + segs[i+1]
		}
	}
	return ""
}

// discussionSearch is the fallback link for a discussion, whose API URL is
// null: GitHub's own search page for that title in that repository.
func discussionSearch(base, repo, title string) string {
	return base + "/" + repo + "/discussions?discussions_q=" + url.QueryEscape(title)
}

// fallback is the last resort: the repository home, or the site root when even
// the repository is unknown. It never returns an invalid URL.
func fallback(base, repo string) string {
	if repo == "" {
		return base
	}
	return base + "/" + repo
}

// isNumeric reports whether s is a run of ASCII digits (an id or a number).
func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
