package gh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// What hopper board shows of a repo's open pull requests. It only reads.

const boardPullsQuery = `query HopperBoardPulls($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    pullRequests(states: OPEN, first: 100, orderBy: {field: CREATED_AT, direction: ASC}) {
      totalCount
      nodes {
        number title url isDraft reviewDecision
        commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
      }
    }
  }
}`

// BoardPull is an open pull request as hopper board shows it.
type BoardPull struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Draft  bool   `json:"draft"`
	// Checks is passing, failing, pending or none, or GitHub's own word in lower case.
	Checks string `json:"checks"`
	// Review is GitHub's review decision in lower case (approved, changes_requested, review_required), or "".
	Review string `json:"review"`
}

// BoardPulls returns a repo's open pull requests, oldest first. A list that GitHub didn't give whole is an
// error, never a shorter one. The user sees nothing of what gh says: the caller has the sentence.
func (c *Client) BoardPulls(ctx context.Context, repo string) ([]BoardPull, error) {
	owner, name, _ := strings.Cut(repo, "/")
	text, err := c.call(ctx, c.one, nil, "api", "graphql", "-f", "query="+boardPullsQuery,
		"-f", "owner="+owner, "-f", "name="+name)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Errors []struct{ Message string }
		Data   struct {
			Repository *struct {
				PullRequests *struct {
					TotalCount *int
					Nodes      []*struct {
						Number         *int
						Title          *string
						URL            *string
						IsDraft        *bool
						ReviewDecision *string
						Commits        *struct {
							Nodes []*struct {
								Commit *struct {
									StatusCheckRollup *struct{ State *string }
								}
							}
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return nil, fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	if len(answer.Errors) > 0 || answer.Data.Repository == nil || answer.Data.Repository.PullRequests == nil {
		return nil, fmt.Errorf("GitHub didn't list the open pull requests of %s", repo)
	}
	list := answer.Data.Repository.PullRequests
	if list.TotalCount == nil || list.Nodes == nil || len(list.Nodes) < *list.TotalCount {
		return nil, fmt.Errorf("GitHub didn't list all open pull requests of %s", repo)
	}
	pulls := []BoardPull{}
	for _, node := range list.Nodes {
		if node == nil || node.Number == nil || node.Title == nil || node.URL == nil || node.IsDraft == nil || node.Commits == nil {
			return nil, errors.New("a part of GitHub's answer is missing")
		}
		pull := BoardPull{Number: *node.Number, Title: *node.Title, URL: *node.URL, Draft: *node.IsDraft, Checks: "none"}
		if node.ReviewDecision != nil {
			pull.Review = strings.ToLower(*node.ReviewDecision)
		}
		for _, commit := range node.Commits.Nodes {
			if commit != nil && commit.Commit != nil && commit.Commit.StatusCheckRollup != nil && commit.Commit.StatusCheckRollup.State != nil {
				pull.Checks = checksWord(*commit.Commit.StatusCheckRollup.State)
			}
		}
		pulls = append(pulls, pull)
	}
	return pulls, nil
}

// checksWord is how a commit's checks ended, in one word.
func checksWord(state string) string {
	switch state {
	case "SUCCESS":
		return "passing"
	case "FAILURE", "ERROR":
		return "failing"
	case "PENDING", "EXPECTED":
		return "pending"
	}
	return strings.ToLower(state)
}
