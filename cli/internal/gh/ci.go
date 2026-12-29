package gh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// What CI asks GitHub about its own runs (#362): cmd/ci decides from it which Mac tests a run needs.

// PullFacts is what a pull request shows now: a run that is started again sees the labels added since.
type PullFacts struct {
	Title    string   `json:"title"`
	HeadRef  string   `json:"head_ref"`
	HeadRepo string   `json:"head_repo"`
	Labels   []string `json:"labels"`
}

// Pull returns what pull request number shows now.
func (c *Client) Pull(ctx context.Context, repo string, number int) (PullFacts, error) {
	var facts PullFacts
	out, err := c.call(ctx, c.one, c.env.Stderr, "api", "repos/"+repo+"/pulls/"+strconv.Itoa(number), "--jq",
		`{title, head_ref: .head.ref, head_repo: (.head.repo.full_name // ""), labels: [.labels[].name]}`)
	if err != nil {
		return facts, err
	}
	if err := json.Unmarshal([]byte(out), &facts); err != nil || facts.Labels == nil {
		return facts, fmt.Errorf("can't read GitHub's answer about pull request %d", number)
	}
	return facts, nil
}

// CIRun is a run of ci.yml.
type CIRun struct {
	ID         int64  `json:"id"`
	HeadSHA    string `json:"head_sha"`
	Event      string `json:"event"`
	Conclusion string `json:"conclusion"`
	HeadRepo   string `json:"head_repo"`
}

// CIRuns returns the successful pull_request runs of ci.yml on commit sha.
func (c *Client) CIRuns(ctx context.Context, repo, sha string) ([]CIRun, error) {
	out, err := c.pages(ctx, "-X", "GET", "repos/"+repo+"/actions/workflows/ci.yml/runs", "-f", "head_sha="+sha,
		"-f", "event=pull_request", "-f", "status=success", "-f", "per_page=100", "--jq",
		`{total: .total_count, items: [.workflow_runs[] | {id, head_sha, event, conclusion, head_repo: (.head_repository.full_name // "")}]}`)
	if err != nil {
		return nil, err
	}
	return counted[CIRun](out, "the CI runs")
}

// Job is a job of a run's latest attempt.
type Job struct {
	Name       string `json:"name"`
	Conclusion string `json:"conclusion"`
}

// RunJobs returns the jobs of the latest attempt of run id.
func (c *Client) RunJobs(ctx context.Context, repo string, id int64) ([]Job, error) {
	out, err := c.pages(ctx, "-X", "GET", "repos/"+repo+"/actions/runs/"+strconv.FormatInt(id, 10)+"/jobs",
		"-f", "filter=latest", "-f", "per_page=100", "--jq",
		`{total: .total_count, items: [.jobs[] | {name, conclusion: (.conclusion // "")}]}`)
	if err != nil {
		return nil, err
	}
	return counted[Job](out, "the jobs of a CI run")
}

// HeadPull is a pull request that a commit is the head of, or was when it merged.
type HeadPull struct {
	Base     string `json:"base"`
	HeadRepo string `json:"head_repo"`
	HeadSHA  string `json:"head_sha"`
}

// HeadPulls returns the pull requests of commit sha, the merged ones too.
func (c *Client) HeadPulls(ctx context.Context, repo, sha string) ([]HeadPull, error) {
	out, err := c.pages(ctx, "-X", "GET", "repos/"+repo+"/commits/"+sha+"/pulls", "-f", "per_page=100", "--jq",
		`[.[] | {base: .base.ref, head_repo: (.head.repo.full_name // ""), head_sha: .head.sha}]`)
	if err != nil {
		return nil, err
	}
	var pulls []HeadPull
	pages := 0
	for values := json.NewDecoder(strings.NewReader(out)); ; pages++ {
		var page []HeadPull
		if err := values.Decode(&page); errors.Is(err, io.EOF) {
			break
		} else if err != nil || page == nil {
			return nil, errors.New("can't read GitHub's list of the commit's pull requests")
		}
		pulls = append(pulls, page...)
	}
	if pages == 0 {
		return nil, errors.New("GitHub gave no list of the commit's pull requests")
	}
	return pulls, nil
}

// counted reads the pages of a list that says how long it is, one {total, items} for each page, as runs does. A
// list that came out shorter is an error: what is missing could be what was asked about.
func counted[T any](out, what string) ([]T, error) {
	var items []T
	total, pages := 0, 0
	for values := json.NewDecoder(strings.NewReader(out)); ; pages++ {
		var page struct {
			Total *int
			Items []T
		}
		if err := values.Decode(&page); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("can't read GitHub's list of %s: %w", what, err)
		}
		if page.Total == nil || page.Items == nil {
			return nil, fmt.Errorf("GitHub's list of %s is incomplete", what)
		}
		total = max(total, *page.Total)
		items = append(items, page.Items...)
	}
	if pages == 0 {
		return nil, fmt.Errorf("GitHub gave no list of %s", what)
	}
	if len(items) < total {
		return nil, fmt.Errorf("only %d of the %d items of %s were listed", len(items), total, what)
	}
	return items, nil
}
