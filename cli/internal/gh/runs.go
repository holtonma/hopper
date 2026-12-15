package gh

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// WorkflowRun is a run of a GitHub Actions workflow.
type WorkflowRun struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"` // "" until it ended
	Event      string `json:"event"`
	CreatedAt  string `json:"created_at"`
	Name       string `json:"name"`
	Path       string `json:"path"`
}

// RunWorkflow returns the file of the workflow that a run belongs to, such as .github/workflows/ci.yml.
// It asks once and for a short time, and says nothing to the user: the train guard waits for it.
func (c *Client) RunWorkflow(ctx context.Context, repo, id string) (string, error) {
	path, err := c.quiet(ctx, c.short, nil, "api", "repos/"+repo+"/actions/runs/"+id, "--jq", ".path")
	path, _, _ = strings.Cut(path, "@") // a reusable workflow has its ref there
	return path, err
}

const runsFilter = `
    {total: .total_count, runs: [.workflow_runs[] | {id, status, conclusion, event, created_at, name, path}]}`

// RunsSince returns the workflow runs that could have changed production, by ID: those on a branch
// made at or after a time, and those of a commit ("" for none). It is an error when GitHub didn't
// give the whole list, since a missing run could be a deploy that is still going.
func (c *Client) RunsSince(ctx context.Context, repo, branch string, since time.Time, commit string) ([]WorkflowRun, error) {
	runs, err := c.runs(ctx, repo, "branch="+branch, "created=>="+since.UTC().Format(time.RFC3339))
	if err != nil || commit == "" {
		return runs, err
	}
	more, err := c.runs(ctx, repo, "head_sha="+commit)
	if err != nil {
		return nil, err
	}
	return distinct(append(runs, more...)), nil
}

func (c *Client) runs(ctx context.Context, repo string, filters ...string) ([]WorkflowRun, error) {
	args := []string{"-X", "GET", "repos/" + repo + "/actions/runs"}
	for _, filter := range filters {
		args = append(args, "-f", filter)
	}
	out, err := c.pages(ctx, append(args, "-f", "per_page=100", "--jq", runsFilter)...)
	if err != nil {
		return nil, err
	}
	var runs []WorkflowRun
	total, pages := 0, 0
	for values := json.NewDecoder(strings.NewReader(out)); ; pages++ {
		var page struct {
			Total *int
			Runs  []WorkflowRun
		}
		if err := values.Decode(&page); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("can't read GitHub's list of workflow runs: %w", err)
		}
		if page.Total == nil || page.Runs == nil {
			return nil, errors.New("GitHub's list of workflow runs is incomplete")
		}
		for _, r := range page.Runs {
			// A missing id reads as 0. Such a run can't be told from another, so it can't be counted.
			if r.ID <= 0 {
				return nil, errors.New("GitHub's list of workflow runs has a run without an id")
			}
		}
		total = max(total, *page.Total)
		runs = append(runs, page.Runs...)
	}
	if pages == 0 {
		return nil, errors.New("GitHub gave no list of workflow runs")
	}
	runs = distinct(runs)
	if len(runs) < total {
		return nil, fmt.Errorf("only %d of the %d workflow runs were listed", len(runs), total)
	}
	return runs, nil
}

// distinct sorts runs by ID and drops those that are there twice: a run that starts while gh asks
// for the pages moves the others on.
func distinct(runs []WorkflowRun) []WorkflowRun {
	slices.SortStableFunc(runs, func(a, b WorkflowRun) int { return cmp.Compare(a.ID, b.ID) })
	return slices.CompactFunc(runs, func(a, b WorkflowRun) bool { return a.ID == b.ID })
}
