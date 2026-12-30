package gh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// What hopper board shows of a repo's open issues, one page at a time. It only reads.

const boardIssuesQuery = `query HopperBoardIssues($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    issues(states: OPEN, first: 100, after: $after, orderBy: {field: CREATED_AT, direction: DESC}) {
      totalCount
      pageInfo { hasNextPage endCursor }
      nodes { number title labels(first: 20) { totalCount nodes { name } } }
    }
  }
}`

// BoardIssue is an open issue as hopper board lists it.
type BoardIssue struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Labels []string `json:"labels"`
	// LabelsTotal is how many labels it has; more than len(Labels) when GitHub gave only the first 20.
	LabelsTotal int `json:"labels_total"`
}

// BoardIssuesPage is one page of a repo's open issues, the newest first.
type BoardIssuesPage struct {
	Total  int          `json:"total"`
	Next   string       `json:"next"` // the cursor of the next page, or "" after the last
	Issues []BoardIssue `json:"issues"`
}

// BoardIssues returns the page of a repo's open issues after a cursor, or the first page when after is "". A
// page that GitHub didn't give whole is an error, never a shorter one.
func (c *Client) BoardIssues(ctx context.Context, repo, after string) (BoardIssuesPage, error) {
	owner, name, _ := strings.Cut(repo, "/")
	args := []string{"api", "graphql", "-f", "query=" + boardIssuesQuery, "-f", "owner=" + owner, "-f", "name=" + name}
	if after != "" {
		args = append(args, "-f", "after="+after)
	}
	text, err := c.call(ctx, c.one, nil, args...)
	if err != nil {
		return BoardIssuesPage{}, err
	}
	var answer struct {
		Errors []struct{ Message string }
		Data   struct {
			Repository *struct {
				Issues *struct {
					TotalCount *int
					PageInfo   *struct {
						HasNextPage *bool
						EndCursor   *string
					}
					Nodes []*struct {
						Number *int
						Title  *string
						Labels *struct {
							TotalCount *int
							Nodes      []*struct{ Name *string }
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return BoardIssuesPage{}, fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	if len(answer.Errors) > 0 || answer.Data.Repository == nil || answer.Data.Repository.Issues == nil {
		return BoardIssuesPage{}, fmt.Errorf("GitHub didn't list the open issues of %s", repo)
	}
	list := answer.Data.Repository.Issues
	if list.TotalCount == nil || list.Nodes == nil || list.PageInfo == nil || list.PageInfo.HasNextPage == nil {
		return BoardIssuesPage{}, errors.New("a part of GitHub's answer is missing")
	}
	page := BoardIssuesPage{Total: *list.TotalCount, Issues: []BoardIssue{}}
	if *list.PageInfo.HasNextPage {
		if list.PageInfo.EndCursor == nil || *list.PageInfo.EndCursor == "" {
			return BoardIssuesPage{}, errors.New("GitHub said there are more issues but not where they start")
		}
		page.Next = *list.PageInfo.EndCursor
	}
	if page.Next == "" && len(list.Nodes) == 0 && after == "" && page.Total > 0 {
		return BoardIssuesPage{}, fmt.Errorf("GitHub didn't list all open issues of %s", repo)
	}
	for _, node := range list.Nodes {
		if node == nil || node.Number == nil || node.Title == nil || node.Labels == nil || node.Labels.TotalCount == nil || node.Labels.Nodes == nil {
			return BoardIssuesPage{}, errors.New("a part of GitHub's answer is missing")
		}
		issue := BoardIssue{Number: *node.Number, Title: *node.Title, Labels: []string{}, LabelsTotal: *node.Labels.TotalCount}
		for _, l := range node.Labels.Nodes {
			if l == nil || l.Name == nil {
				return BoardIssuesPage{}, errors.New("a part of GitHub's answer is missing")
			}
			issue.Labels = append(issue.Labels, *l.Name)
		}
		page.Issues = append(page.Issues, issue)
	}
	return page, nil
}
