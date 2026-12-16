package gh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const branchPulls = `query HopperBranchPrs($owner: String!, $name: String!, $branch: String!) {
  repository(owner: $owner, name: $name) {
    pullRequests(headRefName: $branch, first: 50, orderBy: {field: CREATED_AT, direction: DESC}) {
      totalCount
      nodes { number state headRefOid isCrossRepository }
    }
  }
}`

// BranchPull is a pull request from a branch of the repo itself.
type BranchPull struct {
	Number int
	State  string // OPEN, CLOSED or MERGED
	Head   string // its last commit
}

// BranchPulls returns the pull requests, in any state, from a repo's branch, newest first. One that GitHub
// left out could be open, so a list that isn't whole is an error. The user sees nothing of a failure.
func (c *Client) BranchPulls(ctx context.Context, repo, branch string) ([]BranchPull, error) {
	owner, name, _ := strings.Cut(repo, "/")
	text, err := c.call(ctx, c.one, nil, "api", "graphql", "-f", "query="+branchPulls,
		"-f", "owner="+owner, "-f", "name="+name, "-f", "branch="+branch)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Errors []struct{ Message string }
		Data   struct {
			Repository struct {
				PullRequests struct {
					TotalCount *int
					Nodes      []*struct {
						Number            *int
						State             *string
						HeadRefOid        *string
						IsCrossRepository *bool
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return nil, fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	list := answer.Data.Repository.PullRequests
	if len(answer.Errors) > 0 || list.TotalCount == nil || list.Nodes == nil || len(list.Nodes) < *list.TotalCount {
		return nil, errors.New("GitHub didn't list all pull requests of the branch")
	}
	var pulls []BranchPull
	for _, node := range list.Nodes {
		if node == nil || node.Number == nil || node.State == nil || node.HeadRefOid == nil || node.IsCrossRepository == nil {
			return nil, errors.New("a part of GitHub's answer is missing")
		}
		if !*node.IsCrossRepository {
			pulls = append(pulls, BranchPull{*node.Number, *node.State, *node.HeadRefOid})
		}
	}
	return pulls, nil
}
