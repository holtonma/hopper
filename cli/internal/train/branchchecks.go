package train

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

// What GitHub runs and requires on the default branch.

// historyPages is how many pages of 20 commits are looked at.
const historyPages = 3

// ownCommits is how many commits of the branch itself (not those of merged pull requests) say that a check doesn't
// run on it.
const ownCommits = 5

// branchRuns returns the checks that say how a commit of the default branch did: not those of a pull request or a
// schedule, and of each check and workflow only the newest workflow run, as a new dispatch replaces an old cancelled
// one. JQ_BRANCH_CHECKS in lib/hopper/cmd_train.sh is the same, for depart until #100.
func branchRuns(checks []gh.CommitCheck) []gh.CommitCheck {
	type key struct {
		name     string
		workflow int64
	}
	newest := map[key]int64{}
	var ours []gh.CommitCheck
	for _, c := range checks {
		if slices.Contains([]string{"pull_request", "pull_request_target", "schedule"}, c.Event) {
			continue
		}
		ours = append(ours, c)
		k := key{c.Name, c.Workflow}
		newest[k] = max(newest[k], c.Run)
	}
	return slices.DeleteFunc(ours, func(c gh.CommitCheck) bool { return c.Run != newest[key{c.Name, c.Workflow}] })
}

// branchChecksProblem says that a merge-only train would wait for nothing: a required check was never seen on a push
// to the default branch, by its latest commits. It takes the whole history, or 5 commits of the branch itself, to say
// so; with less it is only a note.
func branchChecksProblem(ctx context.Context, env run.Env, client *gh.Client, repo, branch string, required, optional []string) string {
	unread := fmt.Sprintf("couldn't read the checks on %s's %s, so not checked whether its required checks run there.", repo, branch)
	var commits []gh.BranchCommit
	var missing []string
	after, running := "", false
	for page := 0; page == 0 || after != "" && page < historyPages; page++ {
		more, next, err := client.BranchHistory(ctx, repo, after)
		if err != nil {
			env.Note(unread)
			return ""
		}
		commits, after = append(commits, more...), next
		for {
			if missing, running = notSeen(commits, required, optional); len(missing) == 0 {
				return ""
			}
			// It may be among the checks that the page left out of a commit with more than 100.
			cut := slices.IndexFunc(commits, func(c gh.BranchCommit) bool { return c.More })
			if cut < 0 {
				break
			}
			all, err := client.CommitChecks(ctx, repo, commits[cut].Oid)
			if err != nil {
				env.Note(unread)
				return ""
			}
			commits[cut].Checks, commits[cut].More = all, false
		}
	}
	names := strings.Join(missing, ", ")
	switch {
	case running: // a check can still appear on a commit whose others are running
		return ""
	case after == "" || own(commits) >= ownCommits:
		return fmt.Sprintf("CI: no run of %[1]s was found on pushes to %[2]s, so a merge-only train would wait for nothing; run it on pushes to %[2]s, or correct ci.required", names, branch)
	}
	env.Note(fmt.Sprintf("no run of %s was found on the latest pushes to %s's %s; a merge-only train waits for it there.", names, repo, branch))
	return ""
}

// notSeen returns the required checks that no commit has a run of, and whether anything still runs. A skipped run
// counts only for the optional ones, which may be skipped.
func notSeen(commits []gh.BranchCommit, required, optional []string) (missing []string, running bool) {
	seen := map[string]bool{}
	for _, commit := range commits {
		for _, c := range branchRuns(commit.Checks) {
			seen[c.Name] = seen[c.Name] || c.Result != "SKIPPED" || slices.Contains(optional, c.Name)
			running = running || !c.Done
		}
	}
	for _, name := range required {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	return missing, running
}

// own counts the commits of the branch itself: the first one, its first parent, and so on.
func own(commits []gh.BranchCommit) int {
	parents := map[string]string{}
	for _, commit := range commits {
		parents[commit.Oid] = commit.Parent
	}
	n := 0
	for at := ""; n < len(commits); n++ {
		if n == 0 {
			at = commits[0].Oid
		} else {
			at = parents[at]
		}
		if _, here := parents[at]; !here {
			break
		}
	}
	return n
}

// protectionWarnings says what GitHub's own protection of the default branch, the backstop behind the guard, lacks:
// one sentence when it doesn't require every check in ci.required. Only a warning: it never stops a train. gh's own
// words are dropped, as a repo without rulesets can answer with an error.
func protectionWarnings(ctx context.Context, client *gh.Client, repo, branch string, required []string) []string {
	rules, rulesErr := client.RequiredByRules(ctx, repo, branch)
	classic, classicErr := client.RequiredByProtection(ctx, repo, branch)
	missing := slices.DeleteFunc(slices.Clone(required), func(name string) bool {
		return slices.Contains(rules, name) || slices.Contains(classic, name)
	})
	if len(missing) == 0 {
		return nil
	}
	names, it := strings.Join(missing, ", "), "it"
	if len(missing) > 1 {
		it = "them"
	}
	if rulesErr != nil || classicErr != nil {
		return []string{fmt.Sprintf("couldn't read all of GitHub's rules for %s, so not checked whether it requires %s", branch, names)}
	}
	return []string{fmt.Sprintf("GitHub doesn't require %s on %s, so a PR can be merged without %[3]s; add %[3]s to the branch protection of %[2]s", names, branch, it)}
}
