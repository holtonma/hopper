package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
)

// What the trains' gate asks. A list or a field that its answer depends on and that GitHub left out is an
// error, or marked as such: it must never look like "nothing there". The rest of the trains' calls are in
// lib/hopper/gh.sh until #100.

const trainPulls = `query HopperCars($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    defaultBranchRef { name }
    pullRequests(states: OPEN, first: 100, orderBy: {field: CREATED_AT, direction: ASC}) {
      nodes {
        number title url isDraft mergeable headRefOid headRefName baseRefName isCrossRepository body
        author { login }
        labels(first: 50) { nodes { name } }
        closingIssuesReferences(first: 10) { nodes { number body repository { nameWithOwner } } }
        files(first: 100) { totalCount nodes { path changeType } }
        commits(last: 1) { nodes { commit { oid statusCheckRollup { contexts(first: 100) { pageInfo { hasNextPage } nodes {
          __typename
          ... on CheckRun { name conclusion status }
          ... on StatusContext { context state }
        } } } } } }
      }
    }
  }
}`

// TrainPull is an open pull request, as the gate looks at it.
type TrainPull struct {
	Number     int
	Title, URL string
	Body       string
	Draft      bool
	Fork       bool
	Mergeable  string // MERGEABLE, CONFLICTING, or UNKNOWN while GitHub works it out
	Head       string // its last commit
	Branch     string
	Base       string // the branch it goes into
	Author     string
	Labels     []string
	Closes     []ClosedIssue
	FileCount  int
	// Files are the first 100. FilesRead is false when GitHub gave fewer than that of those there are.
	Files     []PullFile
	FilesRead bool
	// Checked is the commit that Checks are of. GitHub can be a moment behind with it.
	Checked string
	Checks  []Check
	// AllChecks says that Checks are all there are: GitHub gives the first 100, and whether there are more.
	AllChecks bool
}

// ClosedIssue is an issue that merging a pull request closes.
type ClosedIssue struct{ Ref, Body string }

// PullFile is a file that a pull request changes.
type PullFile struct {
	Path   string
	Change string // ADDED, MODIFIED, RENAMED, ...
}

// Check is a check of a commit, and how it ended: SUCCESS, FAILURE, ..., or PENDING.
type Check struct{ Name, Result string }

// rollup is what GitHub says about a commit's checks: the checks of GitHub's apps, and the older statuses.
type rollup struct {
	Contexts struct {
		TotalCount *int
		PageInfo   struct {
			HasNextPage *bool
			EndCursor   string
		}
		Nodes []rollupNode
	}
}

type rollupNode struct {
	Typename                                 string `json:"__typename"`
	Name, Conclusion, Status, Context, State string
	CheckSuite                               struct {
		WorkflowRun struct {
			DatabaseID int64 `json:"databaseId"`
			Event      string
			Workflow   struct {
				DatabaseID int64 `json:"databaseId"`
			}
		}
	}
}

// TrainPulls returns a repo's default branch and its open pull requests, the oldest first.
func (c *Client) TrainPulls(ctx context.Context, repo string) (branch string, pulls []TrainPull, err error) {
	owner, name, _ := strings.Cut(repo, "/")
	text, err := c.GraphQL(ctx, trainPulls, "-f", "owner="+owner, "-f", "name="+name)
	if err != nil {
		return "", nil, err
	}
	var answer struct {
		Data struct {
			Repository struct {
				DefaultBranchRef struct{ Name string }
				PullRequests     struct{ Nodes []*trainPull }
			}
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return "", nil, fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	branch = answer.Data.Repository.DefaultBranchRef.Name
	if branch == "" {
		return "", nil, nil // the caller says so
	}
	if answer.Data.Repository.PullRequests.Nodes == nil {
		return "", nil, errors.New("the pull requests are missing")
	}
	for _, node := range answer.Data.Repository.PullRequests.Nodes {
		if node == nil || node.Number <= 0 || node.HeadRefOid == "" || node.HeadRefName == "" {
			return "", nil, errors.New("a pull request without its number or its head")
		}
		// Each of these can keep a pull request off the trains.
		if node.IsDraft == nil || node.IsCrossRepository == nil || node.Labels == nil || node.Labels.Nodes == nil ||
			node.ClosingIssuesReferences == nil || node.ClosingIssuesReferences.Nodes == nil {
			return "", nil, fmt.Errorf("a part of %s#%d is missing", repo, node.Number)
		}
		pulls = append(pulls, node.pull())
	}
	return branch, pulls, nil
}

type trainPull struct {
	Number                               int
	Title, URL, Mergeable, Body          string
	IsDraft, IsCrossRepository           *bool
	HeadRefOid, HeadRefName, BaseRefName string
	Author                               struct{ Login string }
	Labels                               *struct{ Nodes []struct{ Name string } }
	ClosingIssuesReferences              *struct {
		Nodes []struct {
			Number     int
			Body       string
			Repository struct{ NameWithOwner string }
		}
	}
	Files *struct {
		TotalCount int
		Nodes      []struct{ Path, ChangeType string }
	}
	Commits struct {
		Nodes []struct {
			Commit struct {
				Oid               string
				StatusCheckRollup rollup
			}
		}
	}
}

func (n *trainPull) pull() TrainPull {
	p := TrainPull{
		Number: n.Number, Title: n.Title, URL: n.URL, Body: n.Body, Draft: *n.IsDraft, Fork: *n.IsCrossRepository,
		Mergeable: n.Mergeable, Head: n.HeadRefOid, Branch: n.HeadRefName, Base: n.BaseRefName, Author: n.Author.Login,
	}
	for _, label := range n.Labels.Nodes {
		p.Labels = append(p.Labels, label.Name)
	}
	for _, issue := range n.ClosingIssuesReferences.Nodes {
		p.Closes = append(p.Closes, ClosedIssue{fmt.Sprintf("%s#%d", issue.Repository.NameWithOwner, issue.Number), issue.Body})
	}
	if n.Files != nil {
		p.FileCount = n.Files.TotalCount
		for _, file := range n.Files.Nodes {
			p.Files = append(p.Files, PullFile{file.Path, file.ChangeType})
		}
		p.FilesRead = len(p.Files) >= min(p.FileCount, 100) &&
			!slices.ContainsFunc(p.Files, func(f PullFile) bool { return f.Path == "" || f.Change == "" })
	}
	if len(n.Commits.Nodes) > 0 {
		commit := n.Commits.Nodes[0].Commit
		p.Checked = commit.Oid
		more := commit.StatusCheckRollup.Contexts.PageInfo.HasNextPage
		p.AllChecks = more != nil && !*more
		for _, check := range commit.StatusCheckRollup.Contexts.Nodes {
			p.Checks = append(p.Checks, check.check())
		}
	}
	return p
}

func (n rollupNode) check() Check {
	if n.Typename != "CheckRun" {
		return Check{n.Context, or(n.State, "PENDING")}
	}
	if or(n.Status, "COMPLETED") != "COMPLETED" {
		return Check{n.Name, "PENDING"}
	}
	return Check{n.Name, or(n.Conclusion, "PENDING")}
}

func or(text, other string) string {
	if text == "" {
		return other
	}
	return text
}

// Rename is a file that a pull request renames.
type Rename struct {
	Path     string `json:"path"`
	Previous string `json:"previous"`
}

const renamesFilter = `.[] | select(.status == "renamed" and .previous_filename != null)
      | {path: .filename, previous: .previous_filename} | tojson`

// Renames returns the files that a pull request renames. The user sees what gh says about a failure.
func (c *Client) Renames(ctx context.Context, repo string, number int) ([]Rename, error) {
	text, err := c.pages(ctx, fmt.Sprintf("repos/%s/pulls/%d/files?per_page=100", repo, number), "--jq", renamesFilter)
	if err != nil {
		return nil, err
	}
	return decodeAll[Rename](text)
}

// decodeAll reads the JSON values of a text, one after another.
func decodeAll[T any](text string) ([]T, error) {
	var all []T
	for values := json.NewDecoder(strings.NewReader(text)); ; {
		var v T
		if err := values.Decode(&v); errors.Is(err, io.EOF) {
			return all, nil
		} else if err != nil {
			return nil, fmt.Errorf("GitHub's answer can't be read: %w", err)
		}
		all = append(all, v)
	}
}

// PullDiff returns the diff of a pull request. The user sees what gh says about a failure.
func (c *Client) PullDiff(ctx context.Context, repo string, number int) (string, error) {
	return c.call(ctx, c.one, c.env.Stderr, "pr", "diff", fmt.Sprint(number), "-R", repo)
}

// RequiredByRules returns the checks that a repo's rulesets require before anything gets into a branch. Like
// RequiredByProtection, it says nothing to the user, and is an error when the answer isn't what it should be.
func (c *Client) RequiredByRules(ctx context.Context, repo, branch string) ([]string, error) {
	text, err := c.call(ctx, allPages, nil, "api", "--paginate", "repos/"+repo+"/rules/branches/"+url.QueryEscape(branch)+"?per_page=100")
	if err != nil {
		return nil, err
	}
	pages, err := decodeAll[[]*struct {
		Type       *string
		Parameters struct {
			Checks []*named `json:"required_status_checks"`
		}
	}](text)
	if err != nil {
		return nil, err
	}
	if len(pages) == 0 {
		return nil, errors.New("GitHub gave no list of rules")
	}
	var names []string
	for _, page := range pages {
		if page == nil {
			return nil, errors.New("GitHub gave no list of rules")
		}
		for _, rule := range page {
			if rule == nil || rule.Type == nil {
				return nil, errors.New("a rule without its type")
			}
			if *rule.Type != "required_status_checks" {
				continue
			}
			if rule.Parameters.Checks == nil {
				return nil, errors.New("a rule without its list of checks")
			}
			if names, err = appendNames(names, rule.Parameters.Checks); err != nil {
				return nil, err
			}
		}
	}
	return names, nil
}

// named is a check that GitHub requires.
type named struct{ Context *string }

func appendNames(names []string, checks []*named) ([]string, error) {
	for _, check := range checks {
		if check == nil || check.Context == nil {
			return nil, errors.New("a required check without a name")
		}
		names = append(names, *check.Context)
	}
	return names, nil
}

// RequiredByProtection returns the checks that a branch's classic protection requires: none when that is off.
func (c *Client) RequiredByProtection(ctx context.Context, repo, branch string) ([]string, error) {
	text, err := c.call(ctx, c.one, nil, "api", "repos/"+repo+"/branches/"+url.QueryEscape(branch))
	if err != nil {
		return nil, err
	}
	var answer struct {
		Protection *struct {
			Enabled *bool
			Checks  *struct {
				Level    *string `json:"enforcement_level"`
				Contexts []*string
				Checks   []*named
			} `json:"required_status_checks"`
		}
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		return nil, fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	if answer.Protection == nil || answer.Protection.Enabled == nil {
		return nil, errors.New("GitHub didn't say whether the branch is protected")
	}
	required := answer.Protection.Checks
	if !*answer.Protection.Enabled || required == nil {
		return nil, nil
	}
	// checks is newer than contexts: GitHub can leave one of the two out.
	if required.Contexts == nil && required.Checks == nil {
		return nil, errors.New("the list of required checks is missing")
	}
	names, err := appendNames(nil, required.Checks)
	if err != nil {
		return nil, err
	}
	for _, name := range required.Contexts {
		if name == nil {
			return nil, errors.New("a required check without a name")
		}
		names = append(names, *name)
	}
	if required.Level != nil && *required.Level == "off" {
		return nil, nil
	}
	return names, nil
}

const branchHead = `query HopperBranchHead($owner: String!, $name: String!, $ref: String!) {
  repository(owner: $owner, name: $name) { ref(qualifiedName: $ref) { target { oid } } }
}`

// BranchHead returns the last commit of a branch at GitHub. The user sees nothing of a failure.
func (c *Client) BranchHead(ctx context.Context, repo, branch string) (string, error) {
	return c.BranchHeadSaying(ctx, repo, branch, nil)
}

// BranchHeadSaying is BranchHead, with what gh says about a failure going to stderr (as gh_branch_head did for depart).
func (c *Client) BranchHeadSaying(ctx context.Context, repo, branch string, stderr io.Writer) (string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	head, err := c.call(ctx, c.one, stderr, "api", "graphql", "-f", "query="+branchHead, "-f", "owner="+owner, "-f", "name="+name,
		"-f", "ref=refs/heads/"+branch, "--jq", ".data.repository.ref.target.oid // empty")
	if err == nil && head == "" {
		err = fmt.Errorf("%s has no branch %s", repo, branch)
	}
	return head, err
}

// CommitCheck is a check of a commit on a branch, with what started it.
type CommitCheck struct {
	Check
	Done     bool   // it ended
	Event    string // what started its workflow run: push, pull_request, schedule, ...
	Workflow int64  // -1 for a status, 0 when not known
	Run      int64  // its workflow run, or 0
}

// BranchCommit is a commit of a branch, with its first 100 checks.
type BranchCommit struct {
	Oid    string
	Parent string // its first one, or ""
	Checks []CommitCheck
	More   bool // it has checks that aren't here
}

// Without the steps of a job: 20 commits with them are often too much for GitHub (HTTP 502).
const branchHistory = `query HopperBranchChecks($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) { defaultBranchRef { target { ... on Commit {
    history(first: 20, after: $after) {
      pageInfo { hasNextPage endCursor }
      nodes { oid parents(first: 1) { nodes { oid } } statusCheckRollup { contexts(first: 100) { totalCount pageInfo { hasNextPage endCursor } nodes {
        __typename
        ... on CheckRun { name conclusion status
          checkSuite { app { slug } workflowRun { databaseId event workflow { databaseId } } } }
        ... on StatusContext { context state }
      } } } }
    }
  } } } }
}`

// BranchHistory returns 20 commits of the default branch, the newest first, after a cursor ("" for the first ones).
// next is the cursor of those after them, or "" when there are none. The user sees nothing of a failure.
func (c *Client) BranchHistory(ctx context.Context, repo, after string) (commits []BranchCommit, next string, err error) {
	var answer struct {
		Data struct {
			Repository struct {
				DefaultBranchRef struct {
					Target struct {
						History struct {
							PageInfo struct {
								HasNextPage *bool
								EndCursor   string
							}
							Nodes []struct {
								Oid               string
								Parents           struct{ Nodes []struct{ Oid string } }
								StatusCheckRollup *rollup
							}
						}
					}
				}
			}
		}
	}
	if err := c.ask(ctx, &answer, branchHistory, repo, after); err != nil {
		return nil, "", err
	}
	history := answer.Data.Repository.DefaultBranchRef.Target.History
	if history.Nodes == nil || history.PageInfo.HasNextPage == nil || *history.PageInfo.HasNextPage && history.PageInfo.EndCursor == "" {
		return nil, "", errors.New("a part of the branch's history is missing")
	}
	for _, node := range history.Nodes {
		if node.Oid == "" {
			return nil, "", errors.New("a commit without its ID")
		}
		commit := BranchCommit{Oid: node.Oid}
		if len(node.Parents.Nodes) > 0 {
			commit.Parent = node.Parents.Nodes[0].Oid
		}
		if checks := node.StatusCheckRollup; checks != nil {
			commit.Checks = commitChecks(checks.Contexts.Nodes)
			commit.More = checks.Contexts.PageInfo.HasNextPage == nil || *checks.Contexts.PageInfo.HasNextPage
		}
		commits = append(commits, commit)
	}
	if *history.PageInfo.HasNextPage {
		next = history.PageInfo.EndCursor
	}
	return commits, next, nil
}

// ask sends a query about a repo, with more variables (-f name=value) and a cursor, unless that is "".
func (c *Client) ask(ctx context.Context, answer any, query, repo, after string, args ...string) error {
	owner, name, _ := strings.Cut(repo, "/")
	args = append([]string{"api", "graphql", "-f", "query=" + query, "-f", "owner=" + owner, "-f", "name=" + name}, args...)
	if after != "" {
		args = append(args, "-f", "after="+after)
	}
	text, err := c.call(ctx, c.one, &bytes.Buffer{}, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(text), answer); err != nil {
		return fmt.Errorf("GitHub's answer can't be read: %w", err)
	}
	return nil
}

func commitChecks(nodes []rollupNode) []CommitCheck {
	var checks []CommitCheck
	for _, n := range nodes {
		check := CommitCheck{Check: n.check(), Done: true, Workflow: -1}
		if n.Typename == "CheckRun" {
			check.Result = or(n.Conclusion, "PENDING")
			check.Done = or(n.Status, "COMPLETED") == "COMPLETED"
			run := n.CheckSuite.WorkflowRun
			check.Event, check.Workflow, check.Run = run.Event, run.Workflow.DatabaseID, run.DatabaseID
		}
		if check.Result == "PENDING" || check.Result == "EXPECTED" {
			check.Done = false
		}
		checks = append(checks, check)
	}
	return checks
}

const commitChecksQuery = `query HopperCommitChecks($owner: String!, $name: String!, $oid: GitObjectID!, $after: String) {
  repository(owner: $owner, name: $name) {
    object(oid: $oid) { ... on Commit { oid statusCheckRollup { contexts(first: 100, after: $after) { totalCount pageInfo { hasNextPage endCursor } nodes {
        __typename
        ... on CheckRun { name conclusion status steps(first: 1) { totalCount }
          checkSuite { app { slug } workflowRun { databaseId event workflow { databaseId } } } }
        ... on StatusContext { context state }
      } } } } }
  }
}`

// CommitChecks returns all the checks of a commit. It is an error when there is no such commit, or when GitHub
// didn't give the whole list: a check that isn't in it could be the one that counts. The user sees nothing of it.
func (c *Client) CommitChecks(ctx context.Context, repo, oid string) ([]CommitCheck, error) {
	var nodes []rollupNode
	for after := ""; ; {
		var answer struct {
			Data struct {
				Repository struct {
					Object struct {
						Oid               string
						StatusCheckRollup *rollup
					}
				}
			}
		}
		if err := c.ask(ctx, &answer, commitChecksQuery, repo, after, "-f", "oid="+oid); err != nil {
			return nil, err
		}
		commit := answer.Data.Repository.Object
		if commit.Oid == "" {
			return nil, fmt.Errorf("%s has no commit %s", repo, oid)
		}
		if commit.StatusCheckRollup == nil {
			return commitChecks(nodes), nil
		}
		page := commit.StatusCheckRollup.Contexts
		if page.TotalCount == nil || page.PageInfo.HasNextPage == nil {
			return nil, errors.New("a part of the commit's checks is missing")
		}
		nodes = append(nodes, page.Nodes...)
		if !*page.PageInfo.HasNextPage {
			if len(nodes) < *page.TotalCount {
				return nil, fmt.Errorf("only %d of the commit's %d checks were listed", len(nodes), *page.TotalCount)
			}
			return commitChecks(nodes), nil
		}
		if page.PageInfo.EndCursor == "" || page.PageInfo.EndCursor == after {
			return nil, errors.New("GitHub says the commit has more checks, but not where")
		}
		after = page.PageInfo.EndCursor
	}
}

// OwnIssues returns the issues of a repo that login opened and that changed since then (every page; pull requests
// left out), newest first: one JSON object {ref, author, body} per line, as gh_own_issues in lib/hopper/gh.sh did.
func (c *Client) OwnIssues(ctx context.Context, repo, login, since string) (string, error) {
	return c.pages(ctx, "-X", "GET", "repos/"+repo+"/issues", "-f", "state=all", "-f", "creator="+login, "-f", "since="+since,
		"-f", "per_page=100", "--jq", `.[] | select(.pull_request == null)
      | {ref: "\(.html_url | split("/") | .[-4:-2] | join("/"))#\(.number)", author: .user.login, body} | tojson`)
}

// CreateIssue opens an issue, once, and returns what gh printed: its URL on the last line. What gh says goes to the
// user.
func (c *Client) CreateIssue(ctx context.Context, repo, title, body string) (string, error) {
	return c.write(ctx, c.env.Stderr, "issue", "create", "-R", repo, "--title", title, "--body", body)
}
