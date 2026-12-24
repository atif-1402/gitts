package ghapi

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/atif-1402/gitts/internal/model"
	"github.com/atif-1402/gitts/internal/sanitize"
)

// GraphQL is the small surface the source poller needs.
type GraphQL interface {
	MyPRs(ctx context.Context) ([]WatchedItem, error)
	ReviewRequests(ctx context.Context) ([]WatchedItem, error)
	MyIssues(ctx context.Context) ([]WatchedItem, error)
	MyDiscussions(ctx context.Context) ([]WatchedItem, error)
}

// WatchedItem is a normalized item plus the snapshot state used for transition
// detection (M3).
type WatchedItem struct {
	Item           model.Item
	State          string
	ReviewDecision string
	CIStatus       string
	CommentCount   int
	AnswerID       string
	Actor          string
}

// GQLClient runs GraphQL queries through go-gh.
type GQLClient struct {
	raw *api.GraphQLClient
	log interface{ Debug(string, ...any) }
}

// NewGraphQLClient builds a GraphQL client for M3 source polling.
func NewGraphQLClient(opts Options) (*GQLClient, error) {
	host := opts.Host
	if host == "" {
		host = "github.com"
	}
	clientOpts := api.ClientOptions{Host: host, AuthToken: opts.Token}
	if opts.Transport != nil {
		clientOpts.Transport = opts.Transport
	}
	c, err := api.NewGraphQLClient(clientOpts)
	if err != nil {
		return nil, fmt.Errorf("graphql client: %w", err)
	}
	return &GQLClient{raw: c, log: opts.Log}, nil
}

func (c *GQLClient) do(ctx context.Context, query string, vars map[string]any, out any) error {
	return c.raw.DoWithContext(ctx, query, vars, out)
}

// FetchPR fetches a single PR by repo ("owner/name") and number.
func (c *GQLClient) FetchPR(ctx context.Context, repo string, number int) (WatchedItem, bool, error) {
	owner, name, ok := splitRepo(repo)
	if !ok {
		return WatchedItem{}, false, fmt.Errorf("bad repo %q", repo)
	}
	q := `query($owner:String!, $name:String!, $number:Int!) { repository(owner:$owner, name:$name) { pullRequest(number:$number) {
		number title url updatedAt state isDraft reviewDecision
		comments { totalCount }
		latestReviews(last: 5) { nodes { state author { login } } }
		commits(last:1) { nodes { commit { statusCheckRollup { state } } } }
		repository { nameWithOwner }
	} } }`
	var out struct {
		Repository struct {
			PullRequest *prNode `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := c.raw.DoWithContext(ctx, q, map[string]any{"owner": owner, "name": name, "number": number}, &out); err != nil {
		return WatchedItem{}, false, fmt.Errorf("fetch pr %s#%d: %w", repo, number, err)
	}
	if out.Repository.PullRequest == nil {
		return WatchedItem{}, false, nil
	}
	return out.Repository.PullRequest.watched(model.SourceMyPR, "authored"), true, nil
}

// FetchIssue fetches a single issue by repo and number.
func (c *GQLClient) FetchIssue(ctx context.Context, repo string, number int) (WatchedItem, bool, error) {
	owner, name, ok := splitRepo(repo)
	if !ok {
		return WatchedItem{}, false, fmt.Errorf("bad repo %q", repo)
	}
	q := `query($owner:String!, $name:String!, $number:Int!) { repository(owner:$owner, name:$name) { issue(number:$number) {
		number title url updatedAt state
		comments { totalCount }
		repository { nameWithOwner }
	} } }`
	var out struct {
		Repository struct {
			Issue *struct {
				Number    int       `json:"number"`
				Title     string    `json:"title"`
				URL       string    `json:"url"`
				UpdatedAt time.Time `json:"updatedAt"`
				State     string    `json:"state"`
				Comments  struct {
					TotalCount int `json:"totalCount"`
				} `json:"comments"`
				Repository struct {
					NameWithOwner string `json:"nameWithOwner"`
				} `json:"repository"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := c.raw.DoWithContext(ctx, q, map[string]any{"owner": owner, "name": name, "number": number}, &out); err != nil {
		return WatchedItem{}, false, fmt.Errorf("fetch issue %s#%d: %w", repo, number, err)
	}
	n := out.Repository.Issue
	if n == nil {
		return WatchedItem{}, false, nil
	}
	state := "open"
	if n.State == "CLOSED" {
		state = "closed"
	}
	return WatchedItem{Item: model.Item{Key: fmt.Sprintf("%s:%s#%d", model.SourceMyIssue, n.Repository.NameWithOwner, n.Number), Source: model.SourceMyIssue, Kind: model.KindIssue, Repo: n.Repository.NameWithOwner, Number: n.Number, Title: sanitize.Line(n.Title), Reason: "authored", State: state, WebURL: n.URL, UpdatedAt: n.UpdatedAt, Unread: false}, State: state, CommentCount: n.Comments.TotalCount}, true, nil
}

// FetchDiscussion fetches a single discussion by repo and number.
func (c *GQLClient) FetchDiscussion(ctx context.Context, repo string, number int) (WatchedItem, bool, error) {
	owner, name, ok := splitRepo(repo)
	if !ok {
		return WatchedItem{}, false, fmt.Errorf("bad repo %q", repo)
	}
	q := `query($owner:String!, $name:String!, $number:Int!) { repository(owner:$owner, name:$name) { discussion(number:$number) {
		number title url updatedAt
		comments { totalCount }
		answer { id }
		repository { nameWithOwner }
	} } }`
	var out struct {
		Repository struct {
			Discussion *struct {
				Number    int       `json:"number"`
				Title     string    `json:"title"`
				URL       string    `json:"url"`
				UpdatedAt time.Time `json:"updatedAt"`
				Comments  struct {
					TotalCount int `json:"totalCount"`
				} `json:"comments"`
				Answer *struct {
					ID string `json:"id"`
				} `json:"answer"`
				Repository struct {
					NameWithOwner string `json:"nameWithOwner"`
				} `json:"repository"`
			} `json:"discussion"`
		} `json:"repository"`
	}
	if err := c.raw.DoWithContext(ctx, q, map[string]any{"owner": owner, "name": name, "number": number}, &out); err != nil {
		return WatchedItem{}, false, fmt.Errorf("fetch discussion %s#%d: %w", repo, number, err)
	}
	n := out.Repository.Discussion
	if n == nil {
		return WatchedItem{}, false, nil
	}
	answer := ""
	if n.Answer != nil {
		answer = n.Answer.ID
	}
	return WatchedItem{Item: model.Item{Key: fmt.Sprintf("%s:%s#%d", model.SourceMyDiscussion, n.Repository.NameWithOwner, n.Number), Source: model.SourceMyDiscussion, Kind: model.KindDiscussion, Repo: n.Repository.NameWithOwner, Number: n.Number, Title: sanitize.Line(n.Title), Reason: "authored", State: "open", WebURL: n.URL, UpdatedAt: n.UpdatedAt, Unread: false}, State: "open", CommentCount: n.Comments.TotalCount, AnswerID: answer}, true, nil
}

func splitRepo(repo string) (owner, name string, ok bool) {
	parts := strings.SplitN(repo, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

type prNode struct {
	Number         int       `json:"number"`
	Title          string    `json:"title"`
	URL            string    `json:"url"`
	UpdatedAt      time.Time `json:"updatedAt"`
	State          string    `json:"state"`
	IsDraft        bool      `json:"isDraft"`
	ReviewDecision string    `json:"reviewDecision"`
	Comments       struct {
		TotalCount int `json:"totalCount"`
	} `json:"comments"`
	LatestReviews struct {
		Nodes []struct {
			State  string `json:"state"`
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
		} `json:"nodes"`
	} `json:"latestReviews"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup struct {
					State string `json:"state"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}

func (n prNode) watched(source model.Source, reason string) WatchedItem {
	state := "open"
	switch n.State {
	case "MERGED":
		state = "merged"
	case "CLOSED":
		state = "closed"
	}
	ci := ""
	if len(n.Commits.Nodes) > 0 {
		ci = normalizeCI(n.Commits.Nodes[0].Commit.StatusCheckRollup.State)
	}
	actor := ""
	for i := len(n.LatestReviews.Nodes) - 1; i >= 0; i-- {
		r := n.LatestReviews.Nodes[i]
		if r.Author.Login != "" {
			actor = r.Author.Login
			break
		}
	}
	item := model.Item{
		Key:       fmt.Sprintf("%s:%s#%d", source, n.Repository.NameWithOwner, n.Number),
		Source:    source,
		Kind:      model.KindPullRequest,
		Repo:      n.Repository.NameWithOwner,
		Number:    n.Number,
		Title:     sanitize.Line(n.Title),
		Reason:    reason,
		State:     state,
		Actor:     actor,
		WebURL:    n.URL,
		UpdatedAt: n.UpdatedAt,
		Unread:    false,
	}
	return WatchedItem{Item: item, State: state, ReviewDecision: n.ReviewDecision, CIStatus: ci, CommentCount: n.Comments.TotalCount, Actor: actor}
}

func normalizeCI(s string) string {
	switch s {
	case "SUCCESS":
		return "success"
	case "FAILURE", "ERROR":
		return "failure"
	case "PENDING", "EXPECTED":
		return "pending"
	default:
		return ""
	}
}

func since14d() string {
	return time.Now().UTC().AddDate(0, 0, -14).Format("2006-01-02")
}

// MyPRs lists recently updated pull requests authored by the viewer (all states).
func (c *GQLClient) MyPRs(ctx context.Context) ([]WatchedItem, error) {
	q := fmt.Sprintf(`query { search(query: "is:pr author:@me updated:>=%s", type: ISSUE, first: 50) { nodes { ... on PullRequest {
		number title url updatedAt state isDraft reviewDecision
		comments { totalCount }
		latestReviews(last: 5) { nodes { state author { login } } }
		commits(last:1) { nodes { commit { statusCheckRollup { state } } } }
		repository { nameWithOwner }
	} } } }`, since14d())
	var out struct {
		Search struct {
			Nodes []prNode `json:"nodes"`
		} `json:"search"`
	}
	if err := c.do(ctx, q, nil, &out); err != nil {
		return nil, fmt.Errorf("my prs: %w", err)
	}
	items := make([]WatchedItem, 0, len(out.Search.Nodes))
	for _, n := range out.Search.Nodes {
		if n.Number == 0 {
			continue
		}
		items = append(items, n.watched(model.SourceMyPR, "authored"))
	}
	return items, nil
}

// ReviewRequests lists open PRs where the viewer's review is requested.
func (c *GQLClient) ReviewRequests(ctx context.Context) ([]WatchedItem, error) {
	q := `query { search(query: "is:open is:pr review-requested:@me archived:false", type: ISSUE, first: 50) { nodes { ... on PullRequest {
		number title url updatedAt state isDraft reviewDecision
		comments { totalCount }
		latestReviews(last: 5) { nodes { state author { login } } }
		commits(last:1) { nodes { commit { statusCheckRollup { state } } } }
		repository { nameWithOwner }
	} } } }`
	var out struct {
		Search struct {
			Nodes []prNode `json:"nodes"`
		} `json:"search"`
	}
	if err := c.do(ctx, q, nil, &out); err != nil {
		return nil, fmt.Errorf("review requests: %w", err)
	}
	items := make([]WatchedItem, 0, len(out.Search.Nodes))
	for _, n := range out.Search.Nodes {
		if n.Number == 0 {
			continue
		}
		items = append(items, n.watched(model.SourceReviewRequest, "review_requested"))
	}
	return items, nil
}

func issueNodeToWatched(n struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	UpdatedAt time.Time `json:"updatedAt"`
	State     string    `json:"state"`
	Comments  struct {
		TotalCount int `json:"totalCount"`
	} `json:"comments"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}, reason string) WatchedItem {
	state := "open"
	if n.State == "CLOSED" {
		state = "closed"
	}
	return WatchedItem{
		Item: model.Item{
			Key: fmt.Sprintf("%s:%s#%d", model.SourceMyIssue, n.Repository.NameWithOwner, n.Number), Source: model.SourceMyIssue, Kind: model.KindIssue, Repo: n.Repository.NameWithOwner, Number: n.Number,
			Title: sanitize.Line(n.Title), Reason: reason, State: state, WebURL: n.URL, UpdatedAt: n.UpdatedAt, Unread: false,
		},
		State: state, CommentCount: n.Comments.TotalCount,
	}
}

// MyIssues lists recently updated issues authored by or assigned to the viewer (all states).
func (c *GQLClient) MyIssues(ctx context.Context) ([]WatchedItem, error) {
	type issueNode struct {
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		URL       string    `json:"url"`
		UpdatedAt time.Time `json:"updatedAt"`
		State     string    `json:"state"`
		Comments  struct {
			TotalCount int `json:"totalCount"`
		} `json:"comments"`
		Repository struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"repository"`
	}
	run := func(query string, reason string) ([]WatchedItem, error) {
		q := fmt.Sprintf(`query { search(query: %q, type: ISSUE, first: 50) { nodes { ... on Issue {
			number title url updatedAt state
			comments { totalCount }
			repository { nameWithOwner }
		} } } }`, query)
		var out struct {
			Search struct {
				Nodes []issueNode `json:"nodes"`
			} `json:"search"`
		}
		if err := c.do(ctx, q, nil, &out); err != nil {
			return nil, err
		}
		res := make([]WatchedItem, 0, len(out.Search.Nodes))
		for _, n := range out.Search.Nodes {
			if n.Number == 0 {
				continue
			}
			res = append(res, issueNodeToWatched(n, reason))
		}
		return res, nil
	}
	since := since14d()
	byKey := map[string]WatchedItem{}
	for _, q := range []struct{ q, reason string }{
		{"is:issue author:@me updated:>=" + since, "authored"},
		{"is:issue assignee:@me updated:>=" + since, "assigned"},
	} {
		items, err := run(q.q, q.reason)
		if err != nil {
			return nil, fmt.Errorf("my issues (%s): %w", q.reason, err)
		}
		for _, it := range items {
			if _, exists := byKey[it.Item.Key]; !exists {
				byKey[it.Item.Key] = it
			}
		}
	}
	out := make([]WatchedItem, 0, len(byKey))
	for _, it := range byKey {
		out = append(out, it)
	}
	return out, nil
}

// MyDiscussions lists recent discussions the viewer participates in.
func (c *GQLClient) MyDiscussions(ctx context.Context) ([]WatchedItem, error) {
	q := `query { viewer { repositoryDiscussions(first: 30, orderBy: {field: UPDATED_AT, direction: DESC}) { nodes {
		number title url updatedAt
		comments { totalCount }
		answer { id }
		repository { nameWithOwner }
	} } } }`
	var out struct {
		Viewer struct {
			RepositoryDiscussions struct {
				Nodes []struct {
					Number    int       `json:"number"`
					Title     string    `json:"title"`
					URL       string    `json:"url"`
					UpdatedAt time.Time `json:"updatedAt"`
					Comments  struct {
						TotalCount int `json:"totalCount"`
					} `json:"comments"`
					Answer *struct {
						ID string `json:"id"`
					} `json:"answer"`
					Repository struct {
						NameWithOwner string `json:"nameWithOwner"`
					} `json:"repository"`
				} `json:"nodes"`
			} `json:"repositoryDiscussions"`
		} `json:"viewer"`
	}
	if err := c.do(ctx, q, nil, &out); err != nil {
		return nil, fmt.Errorf("my discussions: %w", err)
	}
	items := make([]WatchedItem, 0, len(out.Viewer.RepositoryDiscussions.Nodes))
	for _, n := range out.Viewer.RepositoryDiscussions.Nodes {
		answer := ""
		if n.Answer != nil {
			answer = n.Answer.ID
		}
		items = append(items, WatchedItem{
			Item: model.Item{
				Key: fmt.Sprintf("%s:%s#%d", model.SourceMyDiscussion, n.Repository.NameWithOwner, n.Number), Source: model.SourceMyDiscussion, Kind: model.KindDiscussion, Repo: n.Repository.NameWithOwner, Number: n.Number,
				Title: sanitize.Line(n.Title), Reason: "authored", State: "open", WebURL: n.URL, UpdatedAt: n.UpdatedAt, Unread: false,
			},
			State: "open", CommentCount: n.Comments.TotalCount, AnswerID: answer,
		})
	}
	return items, nil
}
