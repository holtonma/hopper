package ci

import (
	"context"
	"regexp"
	"strings"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

var sha40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

// The jobs of a full Mac run: every part, and the check that they ran every test once (.github/workflows/ci.yml).
const (
	macCheck = "test (macos-latest)"
	macPart  = "test (macos-latest) part "
)

// repeats says whether a full Mac run already passed on exactly the files of sha, a merge into branch. It was
// scripts/ci-repeats (#247), which counted any good run of a train's release PR. A short run (#362) tests too little,
// so only a full one counts now, whoever's pull request it was. Any doubt is false, so the tests run.
func repeats(ctx context.Context, root string, client *gh.Client, env run.Env, repo, sha, branch string) bool {
	no := func(message string) bool {
		if message != "" {
			note(env, message)
		}
		return false
	}
	line, err := git(ctx, root, "rev-list", "--parents", "-n", "1", sha, "--")
	if err != nil {
		return no("can't read commit " + sha + ", so its tests run.")
	}
	parents := strings.Fields(line)
	if len(parents) != 3 {
		return no("") // not a merge of two
	}
	base, head := parents[1], parents[2]
	// A pull request's run tests its head merged with the base of that moment. The base branch only moves forward,
	// so when the merge's first parent is in the head, so was that base: the run tested the head's own files. They
	// must be the merge's files too.
	if _, err := git(ctx, root, "merge-base", "--is-ancestor", base, head); err != nil {
		return no("")
	}
	if _, err := git(ctx, root, "diff", "--quiet", head, sha, "--"); err != nil {
		return no("")
	}
	// The run must have been of a pull request into this branch: one into another tested other files. A run's own
	// list of pull requests is often empty once they merged, so GitHub is asked for the commit's.
	pulls, err := client.HeadPulls(ctx, repo, head)
	if err != nil {
		return no("can't read the pull requests of " + head + ", so the tests run again.")
	}
	into := false
	for _, p := range pulls {
		if p.HeadRepo != repo || p.HeadSHA != head {
			continue
		}
		if p.Base != branch {
			return no(head + " is the head of a pull request into another branch too, so the tests run again.")
		}
		into = true
	}
	if !into {
		return no("")
	}
	runs, err := client.CIRuns(ctx, repo, head)
	if err != nil {
		return no("can't read the CI runs of " + head + ", so the tests run again.")
	}
	for _, r := range runs {
		if r.HeadSHA != head || r.Event != "pull_request" || r.Conclusion != "success" || r.HeadRepo != repo {
			continue
		}
		jobs, err := client.RunJobs(ctx, repo, r.ID)
		if err != nil {
			return no("can't read the jobs of a CI run of " + head + ", so the tests run again.")
		}
		if full(jobs) {
			return true
		}
	}
	return no("")
}

// full says whether the jobs are those of a full Mac run that passed: at least one part ran, every part passed,
// and so did the check that they ran every test once. A short run's parts are skipped.
func full(jobs []gh.Job) bool {
	parts, checked := 0, false
	for _, j := range jobs {
		switch {
		case strings.HasPrefix(j.Name, macPart):
			if j.Conclusion != "success" {
				return false
			}
			parts++
		case j.Name == macCheck:
			checked = j.Conclusion == "success"
		}
	}
	return parts > 0 && checked
}
