package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// What lanes and worktrees ask: the comments of items, and the pull requests of an issue.

// closing has the pull requests that would close an issue, with what OpenPulls needs.
const closing = `closedByPullRequestsReferences(first: 10, includeClosedPrs: false) {
      nodes { number url state isDraft isCrossRepository headRefName createdAt
              repository { nameWithOwner } }
    }`

const laneItems = `query HopperLaneItems($ids: [ID!]!) {
  nodes(ids: $ids) {
    __typename
    ... on Issue {
      id
      comments(last: 100) { nodes { body createdAt } }
      ` + closing + `
    }
    ... on PullRequest {
      id
      comments(last: 100) { nodes { body createdAt } }
    }
  }
}`

// itemComments is the part of laneItems that hopper desk brief needs.
const itemComments = `query HopperLaneItems($ids: [ID!]!) {
  nodes(ids: $ids) {
    __typename
    ... on Issue {
      id
      comments(last: 100) { nodes { body createdAt } }
    }
    ... on PullRequest {
      id
      comments(last: 100) { nodes { body createdAt } }
    }
  }
}`

const issuePulls = `query HopperIssuePrs($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) {
      ` + closing + `
    }
  }
}`

var (
	// ErrNoNodes says that GitHub's answer has no list of items.
	ErrNoNodes = errors.New("GitHub's answer has no list of items")
	// ErrOddNode says that a part of an item in GitHub's answer has a wrong type.
	ErrOddNode = errors.New("GitHub's answer about an item isn't what hopper expects")
)

// Comment is a comment on an issue or a pull request.
type Comment struct {
	Body      string
	CreatedAt *string
}

// Pull is a pull request that would close an issue.
type Pull struct {
	Number            int
	URL               *string
	State             string
	IsDraft           bool
	IsCrossRepository bool // from a fork
	HeadRefName       *string
	CreatedAt         string
	Repository        struct{ NameWithOwner string }
}

// Ref is owner/repo#12.
func (p Pull) Ref() string { return fmt.Sprintf("%s#%d", p.Repository.NameWithOwner, p.Number) }

type pulls struct{ Nodes []*Pull }

func (p pulls) list() []Pull {
	var all []Pull
	for _, pull := range p.Nodes {
		if pull != nil { // one that we may not see
			all = append(all, *pull)
		}
	}
	return all
}

// OpenPulls are the open pull requests in repo itself, not from a fork, newest first. Of two from the
// same second, the later one in GitHub's list is first.
func OpenPulls(repo string, all []Pull) []Pull {
	var open []Pull
	for _, pull := range all {
		if pull.State == "OPEN" && !pull.IsCrossRepository && jsontext.Lower(pull.Repository.NameWithOwner) == jsontext.Lower(repo) {
			open = append(open, pull)
		}
	}
	slices.SortStableFunc(open, func(a, b Pull) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
	slices.Reverse(open)
	return open
}

// LaneItem is what lane next asks about an item.
type LaneItem struct {
	Comments []Comment // the newest 100, oldest first
	Pulls    []Pull    // that would close it; none for a pull request
}

// LaneItems returns the comments and the pull requests of items, by node ID. One that GitHub doesn't show
// isn't there. An error is ErrUnreachable, ErrNoNodes, ErrOddNode or that of gh, which the user has seen.
func (c *Client) LaneItems(ctx context.Context, ids []string) (map[string]LaneItem, error) {
	nodes, err := c.laneNodes(ctx, laneItems, ids)
	if err != nil {
		return nil, err
	}
	items := map[string]LaneItem{}
	for _, raw := range nodes {
		var node *struct {
			ID       string
			Comments struct{ Nodes []*Comment }
			Pulls    pulls `json:"closedByPullRequestsReferences"`
		}
		if err := json.Unmarshal(raw, &node); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrOddNode, err)
		}
		if node == nil {
			continue
		}
		item := LaneItem{Pulls: node.Pulls.list()}
		for _, comment := range node.Comments.Nodes {
			if comment != nil {
				item.Comments = append(item.Comments, *comment)
			}
		}
		items[node.ID] = item
	}
	return items, nil
}

// LaneComments returns the newest 100 comments of items, oldest first, by node ID. Unlike in LaneItems, an
// item whose comments aren't there whole, or aren't what hopper expects, costs only itself: it isn't in the
// answer, which the caller must check. An error is ErrUnreachable, ErrNoNodes or that of gh.
func (c *Client) LaneComments(ctx context.Context, ids []string) (map[string]LaneItem, error) {
	nodes, err := c.laneNodes(ctx, itemComments, ids)
	if err != nil {
		return nil, err
	}
	items := map[string]LaneItem{}
	for _, raw := range nodes {
		var node *struct {
			ID       *string
			Comments *struct{ Nodes []json.RawMessage }
		}
		if json.Unmarshal(raw, &node) != nil || node == nil || node.ID == nil || node.Comments == nil || node.Comments.Nodes == nil {
			continue
		}
		item, good := LaneItem{}, true
		for _, raw := range node.Comments.Nodes {
			var comment *Comment
			if json.Unmarshal(raw, &comment) != nil {
				good = false
				break
			}
			if comment != nil { // one that we may not see
				item.Comments = append(item.Comments, *comment)
			}
		}
		if good {
			items[*node.ID] = item
		}
	}
	return items, nil
}

// Comments returns the bodies of the newest 100 comments of each issue or pull request, by node ID.
// One that GitHub doesn't show isn't there.
func (c *Client) Comments(ctx context.Context, ids []string) (map[string][]string, error) {
	items, err := c.LaneItems(ctx, ids)
	if err != nil {
		return nil, err
	}
	comments := map[string][]string{}
	for id, item := range items {
		bodies := []string{}
		for _, comment := range item.Comments {
			bodies = append(bodies, comment.Body)
		}
		comments[id] = bodies
	}
	return comments, nil
}

// laneNodes asks about items by node ID, as many at a time as GitHub takes.
func (c *Client) laneNodes(ctx context.Context, query string, ids []string) ([]json.RawMessage, error) {
	var all []json.RawMessage
	for chunk := range slices.Chunk(ids, 100) {
		body, err := json.Marshal(map[string]any{"query": query, "variables": map[string]any{"ids": chunk}})
		if err != nil {
			return nil, err
		}
		send := func(ctx context.Context, limit time.Duration, stderr io.Writer, args ...string) (string, error) {
			out, err := proc.Run(ctx, proc.Cmd{Name: c.program, Args: args, Stdin: bytes.NewReader(body), Stderr: stderr, Unset: proc.HopperOnly, Timeout: limit})
			c.slow(limit, err)
			return string(out), err
		}
		text, err := c.retry(ctx, send, c.one, c.env.Stderr, "api", "graphql", "--input", "-")
		if err != nil {
			return nil, err
		}
		var answer struct {
			Data struct{ Nodes []json.RawMessage }
		}
		if err := json.Unmarshal([]byte(text), &answer); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrNoNodes, err)
		}
		if answer.Data.Nodes == nil {
			return nil, ErrNoNodes
		}
		all = append(all, answer.Data.Nodes...)
	}
	return all, nil
}

// IssuePulls returns the pull requests that would close an issue. An answer without the issue is an
// error: a second pull request must never be started for one that has one.
func (c *Client) IssuePulls(ctx context.Context, repo, number string) ([]Pull, error) {
	owner, name, _ := strings.Cut(repo, "/")
	text, err := c.GraphQL(ctx, issuePulls, "-f", "owner="+owner, "-f", "name="+name, "-F", "number="+number)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Data struct {
			Repository struct {
				Issue *struct {
					Pulls pulls `json:"closedByPullRequestsReferences"`
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return nil, err
	}
	if answer.Data.Repository.Issue == nil {
		return nil, fmt.Errorf("GitHub's answer doesn't have %s#%s", repo, number)
	}
	return answer.Data.Repository.Issue.Pulls.list(), nil
}

// PullHead returns the branch of a pull request, and whether it is from a fork.
func (c *Client) PullHead(ctx context.Context, repo, number string) (branch string, fork bool, err error) {
	text, err := c.call(ctx, c.one, c.env.Stderr, "pr", "view", number, "-R", repo,
		"--json", "headRefName,isCrossRepository", "-q", `"\(.headRefName) \(.isCrossRepository)"`)
	if err != nil {
		return "", false, err
	}
	branch, cross, _ := strings.Cut(text, " ") // a branch's name has no spaces
	return branch, cross == "true", nil
}
