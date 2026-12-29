package gh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// What depart asks of GitHub Actions and of a train's pull requests after the merge (#346): its deploy's runs, a
// re-run or a cancel of one, a workflow's file, the revert PR. Each is the gh call that lib/hopper/gh.sh made, with
// the same arguments. A read that gh_read sent is tried again; one that "$GH" sent once is sent once here too.

// WorkflowRuns returns the runs of a workflow for a commit, as gh prints them: a JSON list of {databaseId, status,
// conclusion, event}. What gh says goes to stderr.
func (c *Client) WorkflowRuns(ctx context.Context, repo, workflow, sha string, stderr io.Writer) (string, error) {
	return c.call(ctx, c.one, stderr, "run", "list", "-R", repo, "--workflow", workflow, "--commit", sha,
		"--json", "databaseId,status,conclusion,event")
}

// Run returns one workflow run as GitHub's API gives it, asked for once. What gh says goes to stderr.
func (c *Client) Run(ctx context.Context, repo, id string, stderr io.Writer) (string, error) {
	return c.once(ctx, c.one, stderr, "api", "repos/"+repo+"/actions/runs/"+id)
}

// httpStatus is the status code on the first line of gh api -i's answer.
var httpStatus = regexp.MustCompile(`^HTTP/[0-9.]+[ \t\v\f\r]+([0-9]{3})`)

// AskRerun asks GitHub to re-run a finished run's failed jobs, and the jobs that need them. It says what is known of
// the request from the HTTP status: accepted, refused (nothing was started), or unknown when the answer doesn't say,
// or was cut off. GitHub's answer itself goes to stderr.
func (c *Client) AskRerun(ctx context.Context, repo, id string, stderr io.Writer) string {
	out, err := c.write(ctx, stderr, "api", "-i", "-X", "POST", "repos/"+repo+"/actions/runs/"+id+"/rerun-failed-jobs")
	if stderr != nil {
		_, _ = io.WriteString(stderr, out+"\n")
	}
	if code, ok := proc.ExitCode(err); errors.Is(err, ErrNoTime) || errors.Is(err, proc.ErrTimeout) || ok && code >= 124 ||
		err != nil && !ok {
		return "unknown"
	}
	first, _, _ := strings.Cut(out, "\n")
	found := httpStatus.FindStringSubmatch(first)
	switch {
	case found == nil:
		return "unknown"
	case found[1][0] == '2':
		return "accepted"
	case found[1] == "408":
		return "unknown"
	case found[1][0] == '4':
		return "refused"
	}
	return "unknown"
}

// WorkflowFile returns a workflow's file at ref ("" for the default branch), raw, asked for once. What gh says goes
// to stderr.
func (c *Client) WorkflowFile(ctx context.Context, repo, file, ref string, stderr io.Writer) (string, error) {
	path := "repos/" + repo + "/contents/.github/workflows/" + file
	if ref != "" {
		path += "?ref=" + ref
	}
	return c.once(ctx, c.one, stderr, "api", "-H", "Accept: application/vnd.github.raw", path)
}

// RunRerun re-runs a run's failed jobs (gh run rerun --failed). All gh prints and says goes to out.
func (c *Client) RunRerun(ctx context.Context, repo, id string, out io.Writer) error {
	return c.logged(ctx, out, "run", "rerun", id, "--failed", "-R", repo)
}

// RunCancel cancels a workflow run that hasn't finished. All gh prints and says goes to out.
func (c *Client) RunCancel(ctx context.Context, repo, id string, out io.Writer) error {
	return c.logged(ctx, out, "run", "cancel", id, "-R", repo)
}

// logged runs gh once for a change, with all it prints and says going to out. It isn't started once ctx is done, and
// then isn't cut off but by the deadline.
func (c *Client) logged(ctx context.Context, out io.Writer, args ...string) error {
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	_, err := c.run(context.WithoutCancel(ctx), proc.Cmd{Name: c.program, Args: args, Stdout: out, Stderr: out, Unset: proc.HopperOnly,
		Timeout: c.one})
	c.slow(c.one, err)
	return err
}

// RunJobsView returns the jobs of a run's last attempt, as gh run view --json jobs prints them. What gh says goes to stderr.
func (c *Client) RunJobsView(ctx context.Context, repo, id string, stderr io.Writer) (string, error) {
	return c.once(ctx, c.one, stderr, "run", "view", id, "-R", repo, "--json", "jobs")
}

const branchPullFilter = `
    map(select(.isCrossRepository != true)) as $p
    | [($p[] | select(.state == "MERGED")), ($p[] | select(.state == "OPEN"))][0] // empty`

// PullForBranch returns this repo's pull request from a branch into base as {number, state, url, headRefOid,
// isCrossRepository}: the merged one, else the open one, else "" (a closed one doesn't count). What gh says goes to
// stderr.
func (c *Client) PullForBranch(ctx context.Context, repo, head, base string, stderr io.Writer) (string, error) {
	return c.call(ctx, c.one, stderr, "pr", "list", "-R", repo, "--head", head, "--base", base, "--state", "all",
		"--json", "number,state,url,headRefOid,isCrossRepository", "--jq", branchPullFilter)
}

// CreatePullLogged opens a pull request (gh_pr_create), with all gh prints and says going to out.
func (c *Client) CreatePullLogged(ctx context.Context, repo, base, head, title, body string, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return context.Cause(ctx)
	}
	_, err := c.run(context.WithoutCancel(ctx), proc.Cmd{
		Name: c.program, Args: []string{"pr", "create", "-R", repo, "--base", base, "--head", head, "--title", title, "--body-file", "-"},
		Stdin: strings.NewReader(body + "\n"), Stdout: out, Stderr: out, Unset: proc.HopperOnly, Timeout: c.one,
	})
	c.slow(c.one, err)
	return err
}

// CommitContexts returns all the checks of a commit as GitHub's rollup has them, a JSON list of contexts
// (gh_commit_checks). It is an error when there is no such commit, or when GitHub didn't give the whole list: a check
// that isn't in it could be the one that failed. What gh says goes to stderr.
func (c *Client) CommitContexts(ctx context.Context, repo, oid string, stderr io.Writer) (string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	all := []json.RawMessage{} // [] when there are none, as jq had it
	for after := ""; ; {
		args := []string{"api", "graphql", "-f", "query=" + commitChecksQuery, "-f", "owner=" + owner, "-f", "name=" + name, "-f", "oid=" + oid}
		if after != "" {
			args = append(args, "-f", "after="+after)
		}
		text, err := c.call(ctx, c.one, stderr, args...)
		if err != nil {
			return "", err
		}
		var answer struct {
			Data struct {
				Repository struct {
					Object *struct {
						Oid               any
						StatusCheckRollup *struct {
							Contexts *contextsPage
						}
					}
				}
			}
		}
		if err := json.Unmarshal([]byte(text), &answer); err != nil {
			return "", errors.New("GitHub's answer about the commit's checks can't be read")
		}
		commit := answer.Data.Repository.Object
		if commit == nil || commit.Oid == nil || commit.Oid == false {
			return "", errors.New(repo + " has no commit " + oid)
		}
		page := &contextsPage{TotalCount: json.RawMessage("0"), PageInfo: pageInfo{HasNextPage: json.RawMessage("false")}}
		if commit.StatusCheckRollup != nil {
			if page = commit.StatusCheckRollup.Contexts; page == nil {
				page = &contextsPage{}
			}
		}
		all = append(all, page.Nodes...)
		switch string(page.PageInfo.HasNextPage) {
		case "false":
			var total float64
			if json.Unmarshal(page.TotalCount, &total) != nil || float64(len(all)) < total {
				return "", errors.New("GitHub didn't list all of the commit's checks")
			}
			list, _ := json.Marshal(all)
			return string(list), nil
		case "true":
		default:
			return "", errors.New("GitHub's answer about the commit's checks can't be read")
		}
		if page.PageInfo.EndCursor == "" || page.PageInfo.EndCursor == after {
			return "", errors.New("GitHub says the commit has more checks, but not where")
		}
		after = page.PageInfo.EndCursor
	}
}

type pageInfo struct {
	HasNextPage json.RawMessage
	EndCursor   string
}

// contextsPage is one page of a rollup's contexts, with each context kept as GitHub wrote it.
type contextsPage struct {
	TotalCount json.RawMessage
	PageInfo   pageInfo
	Nodes      []json.RawMessage
}

// RunsSinceSaying is RunsSince, with what gh says going to stderr.
func (c *Client) RunsSinceSaying(ctx context.Context, repo, branch string, since time.Time, commit string, stderr io.Writer) ([]WorkflowRun, error) {
	return c.WithStderr(stderr).RunsSince(ctx, repo, branch, since, commit)
}
