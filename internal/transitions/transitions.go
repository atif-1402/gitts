// Package transitions detects meaningful M3 state changes between two
// snapshots of a watched item (review requested/approved/changes/commented,
// PR merged/closed, CI failed/fixed, issue comment/closed/reopened, discussion
// reply). First fetch is a quiet baseline: callers only compare when a previous
// snapshot exists.
package transitions

import (
	"encoding/json"
	"fmt"

	"github.com/atif-1402/gitts/internal/model"
)

// Snapshot is the comparable state of a watched item. It is stored in the
// state_snapshots table as JSON so transition detection can compare polls
// without adding columns to the items table.
type Snapshot struct {
	State          string `json:"state,omitempty"`
	ReviewDecision string `json:"review_decision,omitempty"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED, ""
	CIStatus       string `json:"ci_status,omitempty"`       // success, failure, pending, ""
	CommentCount   int    `json:"comment_count,omitempty"`
	AnswerID       string `json:"answer_id,omitempty"` // discussions: answered?
}

func (s Snapshot) String() string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ParseSnapshot decodes a JSON snapshot; unknown/empty input returns zero.
func ParseSnapshot(s string) Snapshot {
	var out Snapshot
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

// EventKind names a meaningful transition (M3).
type EventKind string

const (
	// EventReviewRequested means a PR appeared in the review-requests source.
	EventReviewRequested EventKind = "review_requested"
	// EventReviewApproved means a review decision became APPROVED.
	EventReviewApproved EventKind = "review_approved"
	// EventReviewChanges means a review decision became CHANGES_REQUESTED.
	EventReviewChanges EventKind = "review_changes_requested"
	// EventReviewCommented means a review decision became COMMENTED.
	EventReviewCommented EventKind = "review_commented"
	// EventPRMerged means a PR was merged.
	EventPRMerged EventKind = "pr_merged"
	// EventPRClosed means a PR was closed (not merged).
	EventPRClosed EventKind = "pr_closed"
	// EventCIFailed means CI/checks failed.
	EventCIFailed EventKind = "ci_failed"
	// EventCIFixed means CI/checks recovered from failure.
	EventCIFixed EventKind = "ci_fixed"
	// EventIssueNewComment means an issue gained comments.
	EventIssueNewComment EventKind = "issue_new_comment"
	// EventIssueClosed means an issue was closed.
	EventIssueClosed EventKind = "issue_closed"
	// EventIssueReopened means an issue was reopened.
	EventIssueReopened EventKind = "issue_reopened"
	// EventDiscussionNewReply means a discussion gained replies.
	EventDiscussionNewReply EventKind = "discussion_new_reply"
	// EventDiscussionAnswerAccepted means a discussion answer was marked accepted.
	EventDiscussionAnswerAccepted EventKind = "discussion_answer_accepted"
)

// Event is one meaningful change.
type Event struct {
	Kind EventKind
	Item model.Item
}

// Detect compares previous and current snapshot for an item and returns the
// meaningful transitions. No events are returned when old is the zero/unknown
// baseline (caller handles "first fetch is quiet").
func Detect(old, cur Snapshot, item model.Item) []Event {
	var out []Event

	// PR state transitions
	if item.Kind == model.KindPullRequest {
		if old.State != "merged" && cur.State == "merged" {
			out = append(out, Event{Kind: EventPRMerged, Item: withReason(item, "merged")})
		} else if old.State != "closed" && cur.State == "closed" && old.State != "" {
			out = append(out, Event{Kind: EventPRClosed, Item: withReason(item, "closed")})
		}
		// Review decision transitions (authored PRs)
		if cur.ReviewDecision != old.ReviewDecision && cur.ReviewDecision != "" {
			switch cur.ReviewDecision {
			case "APPROVED":
				out = append(out, Event{Kind: EventReviewApproved, Item: withReason(item, "approved")})
			case "CHANGES_REQUESTED":
				out = append(out, Event{Kind: EventReviewChanges, Item: withReason(item, "changes_requested")})
			case "COMMENTED":
				out = append(out, Event{Kind: EventReviewCommented, Item: withReason(item, "commented")})
			}
		}
		// CI transitions
		out = append(out, detectCI(old, cur, item)...)
		// New comment on PR (comment count increased)
		// (PR comment notifications usually come via inbox; this is a fallback signal)
	}

	// Issue transitions
	if item.Kind == model.KindIssue {
		if old.State != "closed" && cur.State == "closed" && old.State != "" {
			out = append(out, Event{Kind: EventIssueClosed, Item: withReason(item, "closed")})
		}
		if old.State == "closed" && (cur.State == "open" || cur.State == "reopened") {
			out = append(out, Event{Kind: EventIssueReopened, Item: withReason(item, "reopened")})
		}
		if old.CommentCount > 0 && cur.CommentCount > old.CommentCount {
			out = append(out, Event{Kind: EventIssueNewComment, Item: withReason(item, "comment")})
		}
	}

	// Discussion transitions
	if item.Kind == model.KindDiscussion {
		if old.CommentCount > 0 && cur.CommentCount > old.CommentCount {
			out = append(out, Event{Kind: EventDiscussionNewReply, Item: withReason(item, "reply")})
		}
		// answered transition could be surfaced too, but not in the named list
	}

	return out
}

func detectCI(old, cur Snapshot, item model.Item) []Event {
	if cur.CIStatus == "" || cur.CIStatus == old.CIStatus {
		return nil
	}
	switch cur.CIStatus {
	case "failure", "error", "cancelled", "timed_out", "action_required":
		return []Event{{Kind: EventCIFailed, Item: withReason(item, "ci_failed")}}
	case "success":
		// Only "fixed" when it was previously failing.
		if old.CIStatus == "failure" || old.CIStatus == "error" || old.CIStatus == "cancelled" || old.CIStatus == "timed_out" || old.CIStatus == "action_required" {
			return []Event{{Kind: EventCIFixed, Item: withReason(item, "ci_fixed")}}
		}
	}
	return nil
}

func withReason(it model.Item, reason string) model.Item {
	it.Reason = reason
	return it
}

// TitleForEvent renders the notification title/body prefix per brief section 6.
func TitleForEvent(ev Event) (summary, body string) {
	it := ev.Item
	summary = it.Repo
	num := ""
	if it.Number > 0 {
		num = fmt.Sprintf("#%d", it.Number)
	}
	switch ev.Kind {
	case EventPRMerged:
		body = fmt.Sprintf("PR %s merged: %s", num, it.Title)
	case EventPRClosed:
		body = fmt.Sprintf("PR %s closed: %s", num, it.Title)
	case EventCIFailed:
		body = fmt.Sprintf("CI failed on %s: %s", num, it.Title)
	case EventCIFixed:
		body = fmt.Sprintf("CI fixed on %s: %s", num, it.Title)
	case EventReviewApproved:
		body = fmt.Sprintf("PR %s approved: %s", num, it.Title)
	case EventReviewChanges:
		body = fmt.Sprintf("Changes requested on %s: %s", num, it.Title)
	case EventReviewCommented:
		body = fmt.Sprintf("New review on %s: %s", num, it.Title)
	case EventReviewRequested:
		body = fmt.Sprintf("Review requested: %s %s", num, it.Title)
	case EventIssueClosed:
		body = fmt.Sprintf("Issue %s closed: %s", num, it.Title)
	case EventIssueReopened:
		body = fmt.Sprintf("Issue %s reopened: %s", num, it.Title)
	case EventIssueNewComment:
		body = fmt.Sprintf("New comment on %s: %s", num, it.Title)
	case EventDiscussionNewReply:
		body = fmt.Sprintf("New reply: %s", it.Title)
	default:
		body = it.Title
	}
	return summary, body
}
