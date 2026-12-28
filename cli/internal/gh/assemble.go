package gh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// What train assemble asks GitHub (#343): the arguments are those that lib/hopper/gh.sh sent, as the tests compare them.

const pullState = `query HopperPullState($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      number state headRefOid body mergeCommit { oid }
      commits(last: 1) { nodes { commit { oid statusCheckRollup { contexts(first: 100) { pageInfo { hasNextPage } nodes {
        __typename
        ... on CheckRun { name conclusion status }
        ... on StatusContext { context state }
      } } } } } }
    }
  }
}`

// PullState returns what GitHub says of a pull request: its state, head, merge commit, body and the checks of its
// head, as JSON. The user sees nothing of a failure.
func (c *Client) PullState(ctx context.Context, repo string, number int) (string, error) {
	return c.PullStateSaying(ctx, repo, number, nil)
}

// PullStateSaying is PullState, with what gh says about a failure going to stderr (as gh_pull_state did for depart).
func (c *Client) PullStateSaying(ctx context.Context, repo string, number int, stderr io.Writer) (string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	return c.call(ctx, c.one, stderr, "api", "graphql", "-f", "query="+pullState, "-f", "owner="+owner, "-f", "name="+name,
		"-F", "number="+strconv.Itoa(number), "--jq", ".data.repository.pullRequest")
}

// MergePull merges a pull request with a merge commit, only if its head is still head (gh_pr_merge). All that gh
// prints and says goes to out. It isn't started once ctx is done, and then isn't cut off.
func (c *Client) MergePull(ctx context.Context, repo string, number int, head string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	_, err := proc.Run(context.WithoutCancel(ctx), proc.Cmd{Name: c.program, Args: []string{"pr", "merge", strconv.Itoa(number), "-R", repo,
		"--merge", "--match-head-commit", head}, Stdout: out, Stderr: out, Unset: proc.HopperOnly, Timeout: c.one})
	c.slow(c.one, err)
	return err
}

const releasePulls = `query HopperReleasePrs($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    pullRequests(first: 100, after: $after, orderBy: {field: CREATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes { createdAt headRefName isCrossRepository }
    }
  }
}`

// ErrPartial says that GitHub didn't give a whole list.
var ErrPartial = errors.New("GitHub didn't give the whole list")

// ReleaseBranches returns the release branches that a repo's pull requests created at since or later were opened
// from, whatever became of the pull request or the branch, newest first. It reads page after page until one reaches
// back before since; a list that GitHub didn't give whole is an error. It isn't a search, since GitHub's search runs
// behind. since is a time as GitHub writes it, such as 2026-12-13T00:00:00Z. What gh says goes to stderr.
func (c *Client) ReleaseBranches(ctx context.Context, repo, since string, stderr io.Writer) ([]string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	var found []string
	after := ""
	for {
		args := []string{"api", "graphql", "-f", "query=" + releasePulls, "-f", "owner=" + owner, "-f", "name=" + name}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		text, err := c.call(ctx, c.one, stderr, args...)
		if err != nil {
			return nil, err
		}
		var answer struct {
			Errors json.RawMessage
			Data   struct {
				Repository struct {
					PullRequests *struct {
						PageInfo struct {
							HasNextPage *bool
							EndCursor   string
						}
						Nodes []struct {
							CreatedAt         string
							HeadRefName       string
							IsCrossRepository bool
						}
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(text), &answer); err != nil {
			return nil, ErrPartial
		}
		page := answer.Data.Repository.PullRequests
		if len(answer.Errors) > 0 && string(answer.Errors) != "null" || page == nil || page.Nodes == nil {
			return nil, ErrPartial
		}
		older := false
		for _, n := range page.Nodes {
			if !n.IsCrossRepository && strings.HasPrefix(n.HeadRefName, "release/") {
				found = append(found, n.HeadRefName)
			}
			// As jq compares them: as texts.
			older = older || n.CreatedAt < since
		}
		if older {
			return found, nil
		}
		if page.PageInfo.HasNextPage == nil {
			return nil, ErrPartial
		}
		if !*page.PageInfo.HasNextPage {
			return found, nil
		}
		if page.PageInfo.EndCursor == "" || page.PageInfo.EndCursor == after {
			return nil, ErrPartial
		}
		after = page.PageInfo.EndCursor
	}
}

// CreatePull opens a pull request and returns its URL. The body goes on stdin, as it can be too long for an argument.
// What gh says goes to the user.
func (c *Client) CreatePull(ctx context.Context, repo, base, head, title, body string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", context.Cause(ctx)
	}
	out, err := proc.Run(context.WithoutCancel(ctx), proc.Cmd{
		Name: c.program, Args: []string{"pr", "create", "-R", repo, "--base", base, "--head", head, "--title", title, "--body-file", "-"},
		Stdin: strings.NewReader(body + "\n"), Stderr: c.env.Stderr, Unset: proc.HopperOnly, Timeout: c.one,
	})
	c.slow(c.one, err)
	return strings.TrimRight(string(out), "\n"), err
}

// ClosePull closes a pull request with a comment. What gh says goes to stderr.
func (c *Client) ClosePull(ctx context.Context, repo string, number int, comment string, stderr io.Writer) error {
	_, err := c.write(ctx, stderr, "pr", "close", strconv.Itoa(number), "-R", repo, "--comment", comment)
	return err
}
