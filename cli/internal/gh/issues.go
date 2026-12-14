package gh

import (
	"context"
	"strings"
	"time"
)

const itemID = `query HopperItemId($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issueOrPullRequest(number: $number) {
      __typename
      ... on Issue { id }
      ... on PullRequest { id }
    }
  }
}`

// IsPull says whether a number in a repo is a pull request. When GitHub can't say, it is taken for an
// issue and the user isn't told: gh issue view also opens a pull request, just without its branches
// and files.
func (c *Client) IsPull(ctx context.Context, repo, number string) bool {
	return c.isPull(ctx, oneCall, repo, number)
}

func (c *Client) isPull(ctx context.Context, limit time.Duration, repo, number string) bool {
	owner, name, _ := strings.Cut(repo, "/")
	answer, err := c.retry(ctx, c.quiet, limit, nil, "api", "graphql", "-f", "query="+itemID,
		"-f", "owner="+owner, "-f", "name="+name, "-F", "number="+number,
		"--jq", `.data.repository.issueOrPullRequest | select(. != null) | "\(.__typename) \(.id)"`)
	return err == nil && strings.HasPrefix(answer, "PullRequest ")
}

// IssueTitle returns the title of an issue or a pull request.
func (c *Client) IssueTitle(ctx context.Context, repo, number string) (string, error) {
	return c.call(ctx, oneCall, c.env.Stderr, "issue", "view", number, "-R", repo, "--json", "title", "-q", ".title")
}

const issueFields = "number,title,url,state,body,labels,author,createdAt,comments"

// IssueView returns an issue with its comments, as gh prints it in JSON.
func (c *Client) IssueView(ctx context.Context, repo, number string) (string, error) {
	return c.call(ctx, oneCall, c.env.Stderr, "issue", "view", number, "-R", repo, "--json", issueFields)
}

// PullView returns a pull request with its comments, branches and files, as gh prints it in JSON.
func (c *Client) PullView(ctx context.Context, repo, number string) (string, error) {
	return c.call(ctx, oneCall, c.env.Stderr, "pr", "view", number, "-R", repo, "--json",
		issueFields+",headRefName,baseRefName,isDraft,isCrossRepository,files")
}
