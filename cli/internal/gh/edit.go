package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// What changes the board and its issues, and the reads only those commands need. A write is sent once:
// when its answer is lost, nobody knows whether GitHub made the change.

// Those of the project and of issues' links. gh.sh has the same text for what is still shell.
const (
	addItem = `mutation HopperAdd($project: ID!, $content: ID!) {
  addProjectV2ItemById(input: {projectId: $project, contentId: $content}) {
    item {
      id
      fieldValueByName(name: "Status") { ... on ProjectV2ItemFieldSingleSelectValue { name } }
    }
  }
}`
	setOption = `mutation HopperSetOption($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field,
    value: {singleSelectOptionId: $option}}) { projectV2Item { id } }
}`
	setNumber = `mutation HopperSetNumber($project: ID!, $item: ID!, $field: ID!, $number: Float!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field,
    value: {number: $number}}) { projectV2Item { id } }
}`
	clearField = `mutation HopperClear($project: ID!, $item: ID!, $field: ID!) {
  clearProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field}) {
    projectV2Item { id }
  }
}`
	move = `mutation HopperMove($project: ID!, $item: ID!, $after: ID) {
  updateProjectV2ItemPosition(input: {projectId: $project, itemId: $item, afterId: $after}) {
    items(first: 1) { nodes { id } }
  }
}`
	block = `mutation HopperBlock($issue: ID!, $blocker: ID!) {
  addBlockedBy(input: {issueId: $issue, blockingIssueId: $blocker}) { issue { id } }
}`
	unblock = `mutation HopperUnblock($issue: ID!, $blocker: ID!) {
  removeBlockedBy(input: {issueId: $issue, blockingIssueId: $blocker}) { issue { id } }
}`
	laneItems = `query HopperLaneItems($ids: [ID!]!) {
  nodes(ids: $ids) {
    __typename
    ... on Issue {
      id
      comments(last: 100) { nodes { body createdAt } }
      closedByPullRequestsReferences(first: 10, includeClosedPrs: false) {
      nodes { number url state isDraft isCrossRepository headRefName createdAt
              repository { nameWithOwner } }
    }
    }
    ... on PullRequest {
      id
      comments(last: 100) { nodes { body createdAt } }
    }
  }
}`
)

// write runs gh for a change. A signal doesn't cut off one that is on its way, only what would come
// after it: else nobody knew whether GitHub made the change.
func (c *Client) write(ctx context.Context, stderr io.Writer, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", context.Cause(ctx)
	}
	return c.once(context.WithoutCancel(ctx), oneCall, stderr, args...)
}

// ContentID returns the node ID of an issue or a pull request, or ErrMissing.
func (c *Client) ContentID(ctx context.Context, repo, number string) (string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	answer, err := c.GraphQL(ctx, itemID, "-f", "owner="+owner, "-f", "name="+name, "-F", "number="+number,
		"--jq", `.data.repository.issueOrPullRequest | select(. != null) | "\(.__typename) \(.id)"`)
	if err != nil {
		return "", err
	}
	_, id, _ := strings.Cut(answer, " ")
	if id == "" {
		return "", ErrMissing
	}
	return id, nil
}

// AddItem puts an issue or a pull request on the project, and returns its item there with its Status.
// One that is there already is answered as it is; a new one has no Status, or what a workflow of the
// project gave it.
func (c *Client) AddItem(ctx context.Context, project, content string) (item, status string, err error) {
	answer, err := c.GraphQL(ctx, addItem, "-f", "project="+project, "-f", "content="+content,
		"--jq", `.data.addProjectV2ItemById.item | select(.id != null) | "\(.id) \(.fieldValueByName.name // "")"`)
	if err != nil {
		return "", "", err
	}
	item, status, _ = strings.Cut(answer, " ")
	if item == "" {
		return "", "", errors.New("GitHub didn't say which item it added")
	}
	return item, status, nil
}

// SetOption sets a single-select field of an item.
func (c *Client) SetOption(ctx context.Context, project, item, field, option string) error {
	_, err := c.GraphQL(ctx, setOption, "-f", "project="+project, "-f", "item="+item, "-f", "field="+field, "-f", "option="+option)
	return err
}

// SetNumber sets a number field of an item.
func (c *Client) SetNumber(ctx context.Context, project, item, field, number string) error {
	_, err := c.GraphQL(ctx, setNumber, "-f", "project="+project, "-f", "item="+item, "-f", "field="+field, "-F", "number="+number)
	return err
}

// ClearField empties a field of an item.
func (c *Client) ClearField(ctx context.Context, project, item, field string) error {
	_, err := c.GraphQL(ctx, clearField, "-f", "project="+project, "-f", "item="+item, "-f", "field="+field)
	return err
}

// Move puts an item right after another one in the board's order, or first when after is "".
func (c *Client) Move(ctx context.Context, project, item, after string) error {
	args := []string{"-f", "project=" + project, "-f", "item=" + item}
	if after != "" {
		args = append(args, "-f", "after="+after)
	}
	_, err := c.GraphQL(ctx, move, args...)
	return err
}

// Block makes an issue wait for another one. Both are node IDs.
func (c *Client) Block(ctx context.Context, issue, blocker string) error {
	_, err := c.GraphQL(ctx, block, "-f", "issue="+issue, "-f", "blocker="+blocker)
	return err
}

// Unblock ends what Block did.
func (c *Client) Unblock(ctx context.Context, issue, blocker string) error {
	_, err := c.GraphQL(ctx, unblock, "-f", "issue="+issue, "-f", "blocker="+blocker)
	return err
}

// AssignMe assigns an issue or a pull request (kind is issue or pr) to the user.
func (c *Client) AssignMe(ctx context.Context, kind, repo, number string) error {
	_, err := c.write(ctx, c.env.Stderr, kind, "edit", number, "-R", repo, "--add-assignee", "@me")
	return err
}

// Comment posts a comment on an issue or a pull request (kind is issue or pr).
func (c *Client) Comment(ctx context.Context, kind, repo, number, body string) error {
	_, err := c.write(ctx, c.env.Stderr, kind, "comment", number, "-R", repo, "--body", body)
	return err
}

// Reopen reopens an issue. The user sees what gh says only when that fails.
func (c *Client) Reopen(ctx context.Context, repo, number string) error {
	said, err := c.saying(ctx, "issue", "reopen", number, "-R", repo)
	if err != nil && said != "" {
		// There is nowhere left to say that this failed.
		_, _ = fmt.Fprintln(c.env.Stderr, said)
	}
	return err
}

// Close closes an issue as completed, and returns what gh said: the caller shows it only when the
// issue turns out not to be closed after all.
func (c *Client) Close(ctx context.Context, repo, number string) (said string, err error) {
	return c.saying(ctx, "issue", "close", number, "-R", repo, "--reason", "completed")
}

// saying is write, and returns all that gh said.
func (c *Client) saying(ctx context.Context, args ...string) (string, error) {
	var said bytes.Buffer
	out, err := c.write(ctx, &said, args...)
	return strings.TrimRight(said.String()+out, "\n"), err
}

// IssueState returns OPEN or CLOSED.
func (c *Client) IssueState(ctx context.Context, repo, number string) (string, error) {
	return c.call(ctx, oneCall, c.env.Stderr, "issue", "view", number, "-R", repo, "--json", "state", "-q", ".state")
}

// OpenIssues returns the numbers of a repo's open issues, without the pull requests.
func (c *Client) OpenIssues(ctx context.Context, repo string) ([]string, error) {
	text, err := c.pages(ctx, "repos/"+repo+"/issues?state=open&per_page=100",
		"--jq", `.[] | select(.pull_request == null) | .number`)
	return strings.Fields(text), err
}

// OpenDependabotPulls returns the numbers of Dependabot's open pull requests in a repo.
func (c *Client) OpenDependabotPulls(ctx context.Context, repo string) ([]string, error) {
	text, err := c.pages(ctx, "repos/"+repo+"/pulls?state=open&per_page=100",
		"--jq", `.[] | select(.user.login == "dependabot[bot]") | .number`)
	return strings.Fields(text), err
}

// Comments returns the bodies of the newest 100 comments of each issue or pull request, by node ID.
// One that GitHub doesn't show isn't there.
func (c *Client) Comments(ctx context.Context, ids []string) (map[string][]string, error) {
	const atOnce = 100 // GitHub's limit
	comments := map[string][]string{}
	for len(ids) > 0 {
		chunk := ids[:min(atOnce, len(ids))]
		ids = ids[len(chunk):]
		body, err := json.Marshal(map[string]any{"query": laneItems, "variables": map[string]any{"ids": chunk}})
		if err != nil {
			return nil, err
		}
		send := func(ctx context.Context, limit time.Duration, stderr io.Writer, args ...string) (string, error) {
			out, err := proc.Run(ctx, proc.Cmd{Name: c.program, Args: args, Stdin: bytes.NewReader(body), Stderr: stderr, Timeout: limit})
			return string(out), err
		}
		text, err := c.retry(ctx, send, oneCall, c.env.Stderr, "api", "graphql", "--input", "-")
		if err != nil {
			return nil, err
		}
		var answer struct {
			Data struct {
				Nodes []*struct {
					ID       string
					Comments struct {
						Nodes []*struct{ Body string }
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(text), &answer); err != nil {
			return nil, err
		}
		if answer.Data.Nodes == nil {
			return nil, errors.New("GitHub's answer has no comments")
		}
		for _, node := range answer.Data.Nodes {
			if node == nil {
				continue
			}
			bodies := []string{}
			for _, comment := range node.Comments.Nodes {
				if comment != nil {
					bodies = append(bodies, comment.Body)
				}
			}
			comments[node.ID] = bodies
		}
	}
	return comments, nil
}
