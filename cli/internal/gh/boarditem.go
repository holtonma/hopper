package gh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// What hopper board shows of one issue or pull request. It only reads.

const boardItemPull = `number title state isDraft reviewDecision
        commits(last: 1) { nodes { commit { statusCheckRollup { state contexts(first: 50) { totalCount nodes {
          __typename
          ... on CheckRun { name status conclusion }
          ... on StatusContext { context state }
        } } } } } }`

const boardItemQuery = `query HopperBoardItem($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issueOrPullRequest(number: $number) {
      __typename
      ... on Issue {
        number title state createdAt body author { login }
        labels(first: 20) { nodes { name } }
        comments(last: 5) { totalCount nodes { createdAt body author { login } } }
        closedByPullRequestsReferences(first: 5, includeClosedPrs: false) { nodes { ` + boardItemPull + ` } }
      }
      ... on PullRequest {
        ` + boardItemPull + `
        createdAt body author { login }
        labels(first: 20) { nodes { name } }
        comments(last: 5) { totalCount nodes { createdAt body author { login } } }
      }
    }
  }
}`

// BoardItem is an issue or a pull request as hopper board shows it.
type BoardItem struct {
	Kind          string         `json:"kind"` // issue or pr
	Number        int            `json:"number"`
	Title         string         `json:"title"`
	State         string         `json:"state"` // in lower case: open, closed, merged
	Author        string         `json:"author"`
	CreatedAt     string         `json:"created_at"`
	Body          string         `json:"body"`
	Labels        []string       `json:"labels"`
	CommentsTotal int            `json:"comments_total"`
	Comments      []BoardComment `json:"comments"` // the newest, oldest first as GitHub gives them
	// Pulls are the pull request itself, or the open ones that will close the issue.
	Pulls []BoardItemPull `json:"pulls"`
}

// BoardComment is one comment.
type BoardComment struct {
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	Body      string `json:"body"`
}

// BoardItemPull is a pull request with its checks and review.
type BoardItemPull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
	Draft  bool   `json:"draft"`
	Checks string `json:"checks"` // as BoardPull's
	Review string `json:"review"` // as BoardPull's
	// CheckRuns are the checks of its last commit, each with a word as Checks has (or skipped, cancelled, neutral).
	CheckRuns      []BoardCheck `json:"check_runs"`
	CheckRunsTotal int          `json:"check_runs_total"`
}

// BoardCheck is one check of a commit.
type BoardCheck struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type boardItemPullNode struct {
	Number         *int
	Title          *string
	State          *string
	IsDraft        *bool
	ReviewDecision *string
	Commits        *struct {
		Nodes []*struct {
			Commit *struct {
				StatusCheckRollup *struct {
					State    *string
					Contexts *struct {
						TotalCount int
						Nodes      []*struct {
							Typename   string `json:"__typename"`
							Name       string
							Status     string
							Conclusion string
							Context    string
							State      string
						}
					}
				}
			}
		}
	}
}

type author struct{ Login string }

// BoardItem returns an issue or a pull request of a repo, with its newest comments and its pull requests.
// The user sees nothing of what gh says: the caller has the sentence.
func (c *Client) BoardItem(ctx context.Context, repo string, number int) (BoardItem, error) {
	owner, name, _ := strings.Cut(repo, "/")
	text, err := c.call(ctx, c.one, nil, "api", "graphql", "-f", "query="+boardItemQuery,
		"-f", "owner="+owner, "-f", "name="+name, "-F", "number="+strconv.Itoa(number))
	if err != nil {
		return BoardItem{}, err
	}
	var answer struct {
		Errors []struct{ Message string }
		Data   struct {
			Repository *struct {
				IssueOrPullRequest *struct {
					Typename string `json:"__typename"`
					boardItemPullNode
					CreatedAt *string
					Body      *string
					Author    *author
					Labels    *struct{ Nodes []*struct{ Name string } }
					Comments  *struct {
						TotalCount int
						Nodes      []*struct {
							CreatedAt string
							Body      string
							Author    *author
						}
					}
					ClosedByPullRequestsReferences *struct{ Nodes []*boardItemPullNode }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return BoardItem{}, fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	if len(answer.Errors) > 0 || answer.Data.Repository == nil {
		return BoardItem{}, fmt.Errorf("GitHub didn't show %s#%d", repo, number)
	}
	node := answer.Data.Repository.IssueOrPullRequest
	if node == nil {
		return BoardItem{}, fmt.Errorf("%s has no issue or pull request #%d", repo, number)
	}
	if node.Number == nil || node.Title == nil || node.State == nil || node.CreatedAt == nil || node.Body == nil ||
		node.Labels == nil || node.Comments == nil {
		return BoardItem{}, errors.New("a part of GitHub's answer is missing")
	}
	item := BoardItem{
		Number: *node.Number, Title: *node.Title, State: strings.ToLower(*node.State), Author: login(node.Author),
		CreatedAt: *node.CreatedAt, Body: *node.Body, Labels: []string{}, CommentsTotal: node.Comments.TotalCount,
		Comments: []BoardComment{}, Pulls: []BoardItemPull{},
	}
	for _, l := range node.Labels.Nodes {
		if l != nil {
			item.Labels = append(item.Labels, l.Name)
		}
	}
	for _, c := range node.Comments.Nodes {
		if c != nil {
			item.Comments = append(item.Comments, BoardComment{Author: login(c.Author), CreatedAt: c.CreatedAt, Body: c.Body})
		}
	}
	switch node.Typename {
	case "Issue":
		item.Kind = "issue"
		if node.ClosedByPullRequestsReferences == nil {
			return BoardItem{}, errors.New("a part of GitHub's answer is missing")
		}
		for _, p := range node.ClosedByPullRequestsReferences.Nodes {
			pull, err := itemPull(p)
			if err != nil {
				return BoardItem{}, err
			}
			item.Pulls = append(item.Pulls, pull)
		}
	case "PullRequest":
		item.Kind = "pr"
		pull, err := itemPull(&node.boardItemPullNode)
		if err != nil {
			return BoardItem{}, err
		}
		item.Pulls = append(item.Pulls, pull)
	default:
		return BoardItem{}, errors.New("a part of GitHub's answer is missing")
	}
	return item, nil
}

func login(a *author) string {
	if a == nil || a.Login == "" {
		return "ghost"
	}
	return a.Login
}

func itemPull(p *boardItemPullNode) (BoardItemPull, error) {
	if p == nil || p.Number == nil || p.Title == nil || p.State == nil || p.IsDraft == nil || p.Commits == nil {
		return BoardItemPull{}, errors.New("a part of GitHub's answer is missing")
	}
	pull := BoardItemPull{Number: *p.Number, Title: *p.Title, State: strings.ToLower(*p.State), Draft: *p.IsDraft,
		Checks: "none", CheckRuns: []BoardCheck{}}
	if p.ReviewDecision != nil {
		pull.Review = strings.ToLower(*p.ReviewDecision)
	}
	for _, commit := range p.Commits.Nodes {
		if commit == nil || commit.Commit == nil || commit.Commit.StatusCheckRollup == nil {
			continue
		}
		rollup := commit.Commit.StatusCheckRollup
		if rollup.State != nil {
			pull.Checks = checksWord(*rollup.State)
		}
		if rollup.Contexts == nil {
			continue
		}
		pull.CheckRunsTotal = rollup.Contexts.TotalCount
		for _, run := range rollup.Contexts.Nodes {
			switch {
			case run == nil:
			case run.Typename == "StatusContext":
				pull.CheckRuns = append(pull.CheckRuns, BoardCheck{Name: run.Context, State: checksWord(run.State)})
			default:
				pull.CheckRuns = append(pull.CheckRuns, BoardCheck{Name: run.Name, State: runWord(run.Conclusion, run.Status)})
			}
		}
	}
	return pull, nil
}

// runWord is how a check run stands, in the words of checksWord: its conclusion once it has one, else pending.
func runWord(conclusion, status string) string {
	switch conclusion {
	case "SUCCESS":
		return "passing"
	case "FAILURE", "TIMED_OUT", "STARTUP_FAILURE", "ACTION_REQUIRED":
		return "failing"
	case "":
		if status == "" || status == "COMPLETED" {
			return "none"
		}
		return "pending"
	}
	return strings.ToLower(conclusion)
}
