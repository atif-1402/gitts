package transitions

import (
	"testing"

	"github.com/atif-1402/gitts/internal/model"
)

func TestDetectTransitions(t *testing.T) {
	pr := func(state, review, ci string, comments int) (Snapshot, model.Item) {
		return Snapshot{State: state, ReviewDecision: review, CIStatus: ci, CommentCount: comments}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}
	}
	issue := func(state string, comments int) (Snapshot, model.Item) {
		return Snapshot{State: state, CommentCount: comments}, model.Item{Kind: model.KindIssue, Repo: "o/r", Number: 2, Title: "I"}
	}
	disc := func(comments int) (Snapshot, model.Item) {
		return Snapshot{CommentCount: comments}, model.Item{Kind: model.KindDiscussion, Repo: "o/r", Number: 3, Title: "D"}
	}

	tests := []struct {
		name string
		old  Snapshot
		cur  Snapshot
		item model.Item
		want []EventKind
	}{
		{"pr merged", Snapshot{State: "open"}, Snapshot{State: "merged"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventPRMerged}},
		{"pr closed", Snapshot{State: "open"}, Snapshot{State: "closed"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventPRClosed}},
		{"pr closed from unknown baseline is ignored", Snapshot{}, Snapshot{State: "closed"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, nil},
		{"review approved", func() Snapshot { s, _ := pr("open", "", "", 0); return s }(), func() Snapshot { s, _ := pr("open", "APPROVED", "", 0); return s }(), model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventReviewApproved}},
		{"review changes requested", Snapshot{State: "open", ReviewDecision: ""}, Snapshot{State: "open", ReviewDecision: "CHANGES_REQUESTED"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventReviewChanges}},
		{"review commented", Snapshot{State: "open", ReviewDecision: ""}, Snapshot{State: "open", ReviewDecision: "COMMENTED"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventReviewCommented}},
		{"ci failed", Snapshot{State: "open", CIStatus: "pending"}, Snapshot{State: "open", CIStatus: "failure"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventCIFailed}},
		{"ci fixed", Snapshot{State: "open", CIStatus: "failure"}, Snapshot{State: "open", CIStatus: "success"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, []EventKind{EventCIFixed}},
		{"ci success from pending is not fixed", Snapshot{State: "open", CIStatus: "pending"}, Snapshot{State: "open", CIStatus: "success"}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, nil},
		{"issue new comment", func() Snapshot { s, _ := issue("open", 2); return s }(), func() Snapshot { s, _ := issue("open", 3); return s }(), model.Item{Kind: model.KindIssue, Repo: "o/r", Number: 2, Title: "I"}, []EventKind{EventIssueNewComment}},
		{"issue closed", Snapshot{State: "open"}, Snapshot{State: "closed"}, model.Item{Kind: model.KindIssue, Repo: "o/r", Number: 2, Title: "I"}, []EventKind{EventIssueClosed}},
		{"issue reopened", Snapshot{State: "closed"}, Snapshot{State: "open"}, model.Item{Kind: model.KindIssue, Repo: "o/r", Number: 2, Title: "I"}, []EventKind{EventIssueReopened}},
		{"discussion new reply", func() Snapshot { s, _ := disc(1); return s }(), func() Snapshot { s, _ := disc(2); return s }(), model.Item{Kind: model.KindDiscussion, Repo: "o/r", Number: 3, Title: "D"}, []EventKind{EventDiscussionNewReply}},
		{"no change", Snapshot{State: "open", CIStatus: "success", CommentCount: 1}, Snapshot{State: "open", CIStatus: "success", CommentCount: 1}, model.Item{Kind: model.KindPullRequest, Repo: "o/r", Number: 1, Title: "T"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Detect(tt.old, tt.cur, tt.item)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v want %v", kinds(got), tt.want)
			}
			for i := range got {
				if got[i].Kind != tt.want[i] {
					t.Fatalf("got %v want %v", kinds(got), tt.want)
				}
			}
		})
	}
}

func kinds(evs []Event) []EventKind {
	out := make([]EventKind, len(evs))
	for i, e := range evs {
		out[i] = e.Kind
	}
	return out
}
