package ci

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

// AskLabel asks for the full Mac run on any pull request. The run reads the labels when it starts, so adding it and
// choosing "Re-run all jobs" is enough.
const AskLabel = "full-mac-tests"

// fullFor are the paths whose change gets a pull request the full Mac run, as a change to them can break the Mac
// run itself: the workflow, the test runner and its pins, what every test loads, the list of Mac tests, and this
// program with its reads of GitHub. A path ending in / is a folder.
var fullFor = []string{
	".github/", "Makefile", "scripts/test", "scripts/test-parts", "scripts/deps", "test/helpers.bash",
	"test/macos-tests", "cli/cmd/ci/", "cli/internal/ci/", "cli/internal/gh/ci.go",
}

// Why a run's Mac jobs are what they are. One line each, and never a pull request's own text: they go to
// $GITHUB_OUTPUT.
const (
	whyRepeated = "the full Mac run already passed on these files in their pull request."
	whyPush     = "a push gets the full Mac run, as no full run passed on its files in a pull request."
	whyNotPush  = "a push that isn't to a branch gets the full Mac run."
	whyEvent    = "the run's event can't be read, so it gets the full Mac run."
	whyOther    = "only a pull request gets the short Mac run; this run gets the full one."
	whyTrain    = "a train's release PR gets the full Mac run."
	whyUnread   = "the pull request can't be read, so it gets the full Mac run."
	whyAsked    = "the label " + AskLabel + " asks for the full Mac run."
	whyNoMerge  = "the commit that the run tests isn't a merge of two, so it gets the full Mac run."
	whyNoDiff   = "the pull request's files can't be listed, so it gets the full Mac run."
	whyChanges  = "the pull request changes CI, the test runner or the list of Mac tests, so it gets the full Mac run."
	whyShort    = "an ordinary pull request gets the short Mac run; a train's release PR gets the full one."
)

type decision struct {
	tested, full bool
	why          string
}

func planCommand(ctx context.Context, root string, env run.Env) int {
	d := plan(ctx, root, gh.New(env), env)
	why := strings.NewReplacer("\r", " ", "\n", " ").Replace(d.why)
	note(env, why)
	if _, err := fmt.Fprintf(env.Stdout, "tested=%t\nfull=%t\nwhy=%s\n", d.tested, d.full, why); err != nil {
		return say(env, run.Error, "couldn't write the plan; the Mac jobs run in full.")
	}
	return run.OK
}

// event is what plan reads of the event that started the run.
type event struct {
	Ref         string `json:"ref"`
	Number      int    `json:"number"`
	PullRequest *struct {
		Title string `json:"title"`
		Head  struct {
			Ref string `json:"ref"`
		} `json:"head"`
	} `json:"pull_request"`
}

// plan decides what this run's Mac jobs do, from GitHub Actions' settings. When unsure, the full suite runs.
func plan(ctx context.Context, root string, client *gh.Client, env run.Env) decision {
	fullRun := func(why string) decision { return decision{full: true, why: why} }
	repo, sha := env.Getenv("GITHUB_REPOSITORY"), env.Getenv("GITHUB_SHA")
	var ev event
	text, err := os.ReadFile(env.Getenv("GITHUB_EVENT_PATH"))
	if err != nil || json.Unmarshal(text, &ev) != nil || repo == "" || !sha40.MatchString(sha) {
		return fullRun(whyEvent)
	}
	switch env.Getenv("GITHUB_EVENT_NAME") {
	case "push":
		branch, ok := strings.CutPrefix(ev.Ref, "refs/heads/")
		if !ok || branch == "" {
			return fullRun(whyNotPush)
		}
		if repeats(ctx, root, client, env, repo, sha, branch) {
			return decision{tested: true, full: true, why: whyRepeated}
		}
		return fullRun(whyPush)
	case "pull_request":
	default:
		return fullRun(whyOther)
	}
	if ev.PullRequest == nil || ev.Number <= 0 {
		return fullRun(whyEvent)
	}
	if train(ev.PullRequest.Head.Ref, ev.PullRequest.Title) {
		return fullRun(whyTrain)
	}
	// What the pull request shows now: a run started again sees a label added since.
	now, err := client.Pull(ctx, repo, ev.Number)
	if err != nil {
		return fullRun(whyUnread)
	}
	if train(now.HeadRef, now.Title) {
		return fullRun(whyTrain)
	}
	if slices.Contains(now.Labels, AskLabel) {
		return fullRun(whyAsked)
	}
	// The run tests the pull request merged into its base: its first parent is that base.
	line, err := git(ctx, root, "rev-list", "--parents", "-n", "1", sha, "--")
	parents := strings.Fields(line)
	if err != nil || len(parents) != 3 {
		return fullRun(whyNoMerge)
	}
	// -z, so git writes every path as it is, without quoting one that has other than plain ASCII.
	files, err := git(ctx, root, "diff", "--name-only", "--no-renames", "-z", parents[1], sha, "--")
	if err != nil {
		return fullRun(whyNoDiff)
	}
	for _, file := range strings.Split(files, "\x00") {
		if watched(file) {
			return fullRun(whyChanges)
		}
	}
	return decision{why: whyShort}
}

// train says whether a pull request is a train's release PR, by what GitHub shows of it. hopper train assemble
// gives one both a branch release/DAY-N and the title "Train ID" (internal/train/assemble.go), and either is enough:
// a release PR can't get the short run by accident, and one that only looks like it gets more tests, not fewer.
func train(branch, title string) bool {
	return strings.HasPrefix(branch, "release/") || strings.HasPrefix(title, "Train ")
}

func watched(file string) bool {
	for _, path := range fullFor {
		if file == path || strings.HasSuffix(path, "/") && strings.HasPrefix(file, path) {
			return true
		}
	}
	return false
}
