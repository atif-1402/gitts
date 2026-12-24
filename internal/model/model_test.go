package model

import (
	"testing"
	"time"
)

func TestKindFromSubject(t *testing.T) {
	tests := []struct {
		in   string
		want Kind
	}{
		{"PullRequest", KindPullRequest},
		{"Issue", KindIssue},
		{"Discussion", KindDiscussion},
		{"Release", KindRelease},
		{"Commit", KindCommit},
		{"CheckSuite", KindCheckSuite},
		{"CheckRun", KindCheckSuite},
		{"RepositoryInvitation", KindInvitation},
		{"RepositoryVulnerabilityAlert", KindSecurityAlert},
		{"SomethingNewNextYear", KindOther},
		{"", KindOther},
	}
	for _, tt := range tests {
		if got := KindFromSubject(tt.in); got != tt.want {
			t.Errorf("KindFromSubject(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestNerdGlyphCodepoints pins the exact codepoints the brief specifies, so a
// silent change (or a mangled literal) fails the build.
func TestNerdGlyphCodepoints(t *testing.T) {
	tests := []struct {
		kind Kind
		want rune
	}{
		{KindPullRequest, '\uf407'},
		{KindIssue, '\uf41b'},
		{KindDiscussion, '\uf442'},
		{KindRelease, '\uf412'},
		{KindCommit, '\uf417'},
		{KindCheckSuite, '\uf49a'},
		{KindInvitation, '\uf49a'},
		{KindSecurityAlert, '\uf49a'},
		{KindOther, '\uf49a'},
	}
	for _, tt := range tests {
		if got := NerdGlyph(tt.kind); got != tt.want {
			t.Errorf("NerdGlyph(%q) = %#x, want %#x", tt.kind, got, tt.want)
		}
	}

	merged := Item{Kind: KindPullRequest, State: "merged"}
	if got := NerdGlyphItem(merged); got != '\uf419' {
		t.Errorf("merged PR glyph = %#x, want %#x", got, '\uf419')
	}
	open := Item{Kind: KindPullRequest, State: "open"}
	if got := NerdGlyphItem(open); got != '\uf407' {
		t.Errorf("open PR glyph = %#x, want %#x", got, '\uf407')
	}
}

func TestInboxKey(t *testing.T) {
	updated := time.Date(2026, 12, 24, 7, 30, 0, 0, time.UTC)
	a := InboxKey("12345", updated)
	b := InboxKey("12345", updated.Add(time.Second))
	c := InboxKey("54321", updated)
	if a == b {
		t.Error("a new updated_at must produce a new dedupe key")
	}
	if a == c {
		t.Error("different threads must produce different keys")
	}
	if a != InboxKey("12345", updated) {
		t.Error("the key must be stable for the same input")
	}
}
