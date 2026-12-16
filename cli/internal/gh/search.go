package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ReportPhrase is in every issue that was made from a slowdown report.
const ReportPhrase = "Made from hopper report slow"

const reportIssues = `query HopperReportIssues($search: String!) {
  search(type: ISSUE, query: $search, first: 100) {
    nodes { ... on Issue { number url body authorAssociation repository { nameWithOwner } } }
  }
}`

// ReportIssue is an open issue that has ReportPhrase in its text. Author is what its author is to the
// repo, such as OWNER or NONE.
type ReportIssue struct {
	Number int
	URL    string
	Body   string
	Author string
	Repo   string
}

// ReportIssues finds a repo's open issues that may have been made from a slowdown report, the newest first.
// GitHub's search can lag a minute behind. The user sees nothing of a failure: the error has gh's words.
func (c *Client) ReportIssues(ctx context.Context, repo string) ([]ReportIssue, error) {
	var said bytes.Buffer
	text, err := c.retry(ctx, c.quiet, 30*time.Second, &said, "api", "graphql", "-f", "query="+reportIssues,
		"-f", fmt.Sprintf(`search=repo:%s is:issue is:open in:body sort:created-desc "%s"`, repo, ReportPhrase))
	if err != nil {
		if words := strings.TrimSpace(said.String()); words != "" {
			return nil, errors.New(words)
		}
		return nil, fmt.Errorf("gh couldn't search %s: %w", repo, err)
	}
	var answer struct {
		Data struct {
			Search struct {
				Nodes []struct {
					Number            int
					URL, Body         string
					AuthorAssociation string
					Repository        struct{ NameWithOwner string }
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return nil, fmt.Errorf("GitHub's answer to the search can't be read: %w", err)
	}
	var found []ReportIssue
	for _, node := range answer.Data.Search.Nodes {
		found = append(found, ReportIssue{node.Number, node.URL, node.Body, node.AuthorAssociation, node.Repository.NameWithOwner})
	}
	return found, nil
}
