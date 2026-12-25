// Package model holds the internal types every other package speaks in: one
// normalised Item shape for inbox notifications and for the GraphQL sources.
package model

import "time"

// Kind classifies what an item is about.
type Kind string

// The kinds gitts understands. Anything GitHub invents next becomes KindOther
// rather than an error: we degrade, we never fail to display something.
const (
	KindPullRequest   Kind = "pull_request"
	KindIssue         Kind = "issue"
	KindDiscussion    Kind = "discussion"
	KindRelease       Kind = "release"
	KindCommit        Kind = "commit"
	KindCheckSuite    Kind = "check_suite"
	KindInvitation    Kind = "invitation"
	KindSecurityAlert Kind = "security_alert"
	KindOther         Kind = "other"
)

// KindFromSubject maps GitHub's notification subject.type to a Kind.
func KindFromSubject(subjectType string) Kind {
	switch subjectType {
	case "PullRequest":
		return KindPullRequest
	case "Issue":
		return KindIssue
	case "Discussion":
		return KindDiscussion
	case "Release":
		return KindRelease
	case "Commit":
		return KindCommit
	case "CheckSuite", "CheckRun":
		return KindCheckSuite
	case "RepositoryInvitation":
		return KindInvitation
	case "RepositoryVulnerabilityAlert":
		return KindSecurityAlert
	default:
		return KindOther
	}
}

// Source says where an item came from.
type Source string

// The watched sources (section 5 of the brief).
const (
	SourceInbox         Source = "inbox"
	SourceMyPR          Source = "my_pr"
	SourceMyIssue       Source = "my_issue"
	SourceMyDiscussion  Source = "my_discussion"
	SourceReviewRequest Source = "review_request"
)

// AllSources lists every source in a stable order.
func AllSources() []Source {
	return []Source{SourceInbox, SourceMyPR, SourceMyIssue, SourceMyDiscussion, SourceReviewRequest}
}

// NerdGlyph returns the Octicons codepoint (as a rune) used for a kind in
// Nerd Font glyph modes (TUI/CLI rows).
// Codepoints are escapes so the source stays readable in any editor; they are
// exactly the set the brief specifies, and anything else falls back to the
// bell rather than inventing codepoints.
func NerdGlyph(k Kind) rune {
	switch k {
	case KindPullRequest:
		return '\uf407' // nf-oct-git_pull_request
	case KindIssue:
		return '\uf41b' // nf-oct-issue_opened
	case KindDiscussion:
		return '\uf442' // nf-oct-comment_discussion
	case KindRelease:
		return '\uf412' // nf-oct-tag
	case KindCommit:
		return '\uf417' // nf-oct-git_commit
	default:
		return '\uf49a' // nf-oct-bell (check suites, invitations, alerts, other)
	}
}

// NerdGlyphItem is NerdGlyph with the state-aware extras: a merged pull
// request gets its own glyph.
func NerdGlyphItem(item Item) rune {
	if item.Kind == KindPullRequest && item.State == "merged" {
		return '\uf419' // nf-oct-git_merge
	}
	return NerdGlyph(item.Kind)
}

// NerdGlyphMerged is the merged-pull-request glyph, kept separate so the
// icons package can ask for it directly when it needs the state-aware form.
func NerdGlyphMerged() rune {
	return '\uf419' // nf-oct-git_merge
}

// KindLabel is the human word for a kind, used in notification bodies
// ("<kind> · <reason>: <title>", section 6) and later in the TUI.
func KindLabel(k Kind) string {
	switch k {
	case KindPullRequest:
		return "PR"
	case KindIssue:
		return "issue"
	case KindDiscussion:
		return "discussion"
	case KindRelease:
		return "release"
	case KindCommit:
		return "commit"
	case KindCheckSuite:
		return "CI"
	case KindInvitation:
		return "invitation"
	case KindSecurityAlert:
		return "security alert"
	default:
		return "notification"
	}
}

// Item is the normalised shape every source produces (section 5).
type Item struct {
	Key       string    `json:"key"`       // stable dedupe key
	Source    Source    `json:"source"`    // Inbox | MyPR | MyIssue | MyDiscussion | ReviewRequest
	ThreadID  string    `json:"thread_id"` // notification thread id, empty for non-inbox items
	Kind      Kind      `json:"kind"`      // PullRequest, Issue, ...
	Repo      string    `json:"repo"`      // owner/name
	Number    int       `json:"number"`
	Title     string    `json:"title"`  // sanitised
	Reason    string    `json:"reason"` // mention, review_requested, assign, ...
	State     string    `json:"state"`  // open, closed, merged, draft, answered, ...
	Actor     string    `json:"actor"`
	WebURL    string    `json:"url"` // resolved or lazily resolvable
	APIURL    string    `json:"-"`
	UpdatedAt time.Time `json:"updated_at"`
	Unread    bool      `json:"unread"`
	// Attention is set when a watched-source transition fired a notification and
	// cleared when the user opens the item. Distinct from inbox unread.
	Attention bool `json:"attention"`
	Done      bool `json:"done,omitempty"`
}

// InboxKey builds the dedupe key for an inbox item: the thread plus the
// updated_at stamp. A new comment on an existing thread changes updated_at,
// so the key changes and the event is seen exactly once (section 11).
func InboxKey(threadID string, updatedAt time.Time) string {
	return threadID + "@" + updatedAt.UTC().Format(time.RFC3339)
}
