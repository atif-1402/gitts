package urlmap

import (
	"testing"

	"github.com/atif-1402/gitts/internal/model"
)

func TestResolve(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		want string
	}{
		// --- the bread and butter: API URL -> web URL -------------------
		{
			name: "pull request",
			in:   Input{APIURL: "https://api.github.com/repos/atif-1402/gitts/pulls/42", Repo: "atif-1402/gitts"},
			want: "https://github.com/atif-1402/gitts/pull/42",
		},
		{
			name: "issue",
			in:   Input{APIURL: "https://api.github.com/repos/atif-1402/gitts/issues/7", Repo: "atif-1402/gitts"},
			want: "https://github.com/atif-1402/gitts/issues/7",
		},
		{
			name: "commit",
			in:   Input{APIURL: "https://api.github.com/repos/atif-1402/gitts/commits/abcdef1234567890", Repo: "atif-1402/gitts"},
			want: "https://github.com/atif-1402/gitts/commit/abcdef1234567890",
		},

		// --- comment anchors (section 7) --------------------------------
		{
			name: "issue comment anchor for a mention",
			in: Input{
				APIURL:           "https://api.github.com/repos/o/r/issues/7",
				LatestCommentURL: "https://api.github.com/repos/o/r/issues/comments/991",
				Reason:           "mention",
				Repo:             "o/r",
			},
			want: "https://github.com/o/r/issues/7#issuecomment-991",
		},
		{
			name: "review comment anchor for a comment reason",
			in: Input{
				APIURL:           "https://api.github.com/repos/o/r/pulls/42",
				LatestCommentURL: "https://api.github.com/repos/o/r/pulls/comments/552",
				Reason:           "comment",
				Repo:             "o/r",
			},
			want: "https://github.com/o/r/pull/42#discussion_r552",
		},
		{
			name: "author reason anchors too",
			in: Input{
				APIURL:           "https://api.github.com/repos/o/r/issues/7",
				LatestCommentURL: "https://api.github.com/repos/o/r/issues/comments/12",
				Reason:           "author",
				Repo:             "o/r",
			},
			want: "https://github.com/o/r/issues/7#issuecomment-12",
		},
		{
			name: "review_requested links to the thread top",
			in: Input{
				APIURL:           "https://api.github.com/repos/o/r/pulls/42",
				LatestCommentURL: "https://api.github.com/repos/o/r/pulls/comments/552",
				Reason:           "review_requested",
				Repo:             "o/r",
			},
			want: "https://github.com/o/r/pull/42",
		},
		{
			name: "state_change links to the thread top",
			in: Input{
				APIURL:           "https://api.github.com/repos/o/r/issues/7",
				LatestCommentURL: "https://api.github.com/repos/o/r/issues/comments/12",
				Reason:           "state_change",
				Repo:             "o/r",
			},
			want: "https://github.com/o/r/issues/7",
		},
		{
			name: "non-numeric comment id is ignored",
			in: Input{
				APIURL:           "https://api.github.com/repos/o/r/issues/7",
				LatestCommentURL: "https://api.github.com/repos/o/r/issues/comments/../../etc/passwd",
				Reason:           "mention",
				Repo:             "o/r",
			},
			want: "https://github.com/o/r/issues/7",
		},

		// --- GitHub Enterprise ------------------------------------------
		{
			name: "GHE pull request",
			in: Input{
				Host:   "ghe.example.com",
				APIURL: "https://ghe.example.com/api/v3/repos/acme/widget/pulls/9",
				Repo:   "acme/widget",
			},
			want: "https://ghe.example.com/acme/widget/pull/9",
		},
		{
			name: "GHE issue with comment anchor",
			in: Input{
				Host:             "ghe.example.com",
				APIURL:           "https://ghe.example.com/api/v3/repos/acme/widget/issues/3",
				LatestCommentURL: "https://ghe.example.com/api/v3/repos/acme/widget/issues/comments/77",
				Reason:           "mention",
				Repo:             "acme/widget",
			},
			want: "https://ghe.example.com/acme/widget/issues/3#issuecomment-77",
		},

		// --- the kinds with special handling ----------------------------
		{
			name: "release needs the network",
			in:   Input{APIURL: "https://api.github.com/repos/o/r/releases/12345", Repo: "o/r"},
			want: "",
		},
		{
			name: "invitation",
			in:   Input{APIURL: "https://api.github.com/repos/o/r/invitations/7", Repo: "o/r"},
			want: "https://github.com/o/r/invitations",
		},
		{
			name: "security alert",
			in:   Input{APIURL: "https://api.github.com/repos/o/r/vulnerability-alerts/1", Repo: "o/r"},
			want: "https://github.com/o/r/security",
		},
		{
			name: "check suite",
			in:   Input{APIURL: "https://api.github.com/repos/o/r/check-suites/88", Repo: "o/r"},
			want: "https://github.com/o/r/actions",
		},
		{
			name: "workflow run",
			in:   Input{APIURL: "https://api.github.com/repos/o/r/actions/runs/987", Repo: "o/r"},
			want: "https://github.com/o/r/actions/runs/987",
		},
		{
			name: "discussion falls back to a title search",
			in:   Input{Kind: model.KindDiscussion, Repo: "o/r", Title: "How do I configure this?"},
			want: "https://github.com/o/r/discussions?discussions_q=How+do+I+configure+this%3F",
		},
		{
			name: "a title without a discussion kind does not search",
			in:   Input{Repo: "o/r", Title: "Some release notes"},
			want: "https://github.com/o/r",
		},

		// --- safety rails ----------------------------------------------
		{
			name: "known web URL wins",
			in: Input{
				WebURL: "https://github.com/o/r/pull/42",
				APIURL: "https://api.github.com/repos/o/r/pulls/42",
				Repo:   "o/r",
			},
			want: "https://github.com/o/r/pull/42",
		},
		{
			name: "hostile web URL is refused",
			in: Input{
				WebURL: "https://evil.example.com/steal",
				APIURL: "https://api.github.com/repos/o/r/pulls/42",
				Repo:   "o/r",
			},
			want: "https://github.com/o/r/pull/42",
		},
		{
			name: "javascript scheme refused",
			in: Input{
				WebURL: "javascript:alert(1)",
				APIURL: "https://api.github.com/repos/o/r/issues/7",
				Repo:   "o/r",
			},
			want: "https://github.com/o/r/issues/7",
		},
		{
			name: "API URL on a foreign host maps to the repo home",
			in:   Input{APIURL: "https://evil.example.com/repos/o/r/pulls/1", Repo: "o/r"},
			want: "https://github.com/o/r",
		},
		{
			name: "API URL on http is refused",
			in:   Input{APIURL: "http://api.github.com/repos/o/r/pulls/1", Repo: "o/r"},
			want: "https://github.com/o/r",
		},
		{
			name: "unparseable URL falls back",
			in:   Input{APIURL: "::::not a url::::", Repo: "o/r"},
			want: "https://github.com/o/r",
		},
		{
			name: "bare comment URL has no issue number",
			in:   Input{APIURL: "https://api.github.com/repos/o/r/issues/comments/991", Repo: "o/r"},
			want: "https://github.com/o/r",
		},
		{
			name: "no information at all still yields a valid URL",
			in:   Input{},
			want: "https://github.com",
		},
		{
			name: "GHE host with no other info",
			in:   Input{Host: "ghe.example.com"},
			want: "https://ghe.example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Resolve(tt.in)
			if got != tt.want {
				t.Errorf("Resolve() = %q, want %q", got, tt.want)
			}
			// Whatever we hand to a browser must be a valid absolute URL.
			if got != "" && !hasSchemeHTTPS(got) {
				t.Errorf("Resolve() = %q, which is not an absolute https URL", got)
			}
		})
	}
}

// TestResolveNeverEmptyForNonRelease makes the "never produce an invalid URL"
// rule explicit: only releases may defer to the network.
func TestResolveNeverEmptyForNonRelease(t *testing.T) {
	inputs := []Input{
		{APIURL: "https://api.github.com/repos/o/r/pulls/1"},
		{APIURL: "https://api.github.com/repos/o/r/issues/2"},
		{APIURL: "https://api.github.com/repos/o/r/commits/abc"},
		{APIURL: "https://api.github.com/repos/o/r/check-suites/9"},
		{APIURL: "https://api.github.com/repos/o/r/whatever/1"},
		{Repo: "o/r"},
		{},
	}
	for _, in := range inputs {
		if got := Resolve(in); got == "" {
			t.Errorf("Resolve(%+v) returned an empty URL", in)
		}
	}
}

func TestAllowed(t *testing.T) {
	tests := []struct {
		webURL string
		host   string
		want   bool
	}{
		{"https://github.com/o/r/pull/1", "github.com", true},
		{"https://github.com/o/r/pull/1", "", true},
		{"https://GitHub.com/o/r", "github.com", true},
		{"https://ghe.example.com/o/r", "ghe.example.com", true},
		{"https://evil.com/o/r", "github.com", false},
		{"https://github.com.evil.com/o/r", "github.com", false},
		{"https://sub.github.com/o/r", "github.com", false},
		{"http://github.com/o/r", "github.com", false},
		{"ftp://github.com/o/r", "github.com", false},
		{"javascript:alert(1)", "github.com", false},
		{"", "github.com", false},
		{"not a url", "github.com", false},
	}
	for _, tt := range tests {
		if got := Allowed(tt.webURL, tt.host); got != tt.want {
			t.Errorf("Allowed(%q, %q) = %v, want %v", tt.webURL, tt.host, got, tt.want)
		}
	}
}

func hasSchemeHTTPS(u string) bool {
	return len(u) > 8 && u[:8] == "https://"
}
