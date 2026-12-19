package train

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// rex-pair's review records, which are only read here.

// reviewLooks is how many reviews of one item are looked at, from the first ID on.
const reviewLooks = 20

// errNoCheckout says that there is no checkout to compare a review's commits in.
var errNoCheckout = errors.New("no local checkout")

// reviewed is what reviewProblem asks about: the review must be of the whole difference between a branch of a
// repo and its default branch, at exactly its head.
type reviewed struct {
	repo, head, branch string
	checkout           string // a folder that has the commits, or ""
}

// reviewDirs returns the folders with a review's records, one for each plan that has a review with that ID.
func reviewDirs(env run.Env, id string) []string {
	plans := env.Getenv("REX_PAIR_PLANS")
	if plans == "" {
		plans = env.Getenv("HOME") + "/.claude/plans"
	}
	plans += "/rex-pair-reviews"
	var dirs []string
	for _, plan := range trainstate.Shown(plans) {
		dir := plans + "/" + plan + "/runs/" + id
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// latestStatus returns the record of the last plan round ("round") or diff audit ("diff") in a review's folder.
// found is false when there is none, and the object nil when it can't be read.
func latestStatus(dir, kind string) (status *jsontext.Object, found bool) {
	name := regexp.MustCompile(`^` + kind + `-([0-9]+)\.status\.json$`)
	best, file := 0, ""
	for _, entry := range trainstate.Shown(dir) {
		if m := name.FindStringSubmatch(entry); m != nil && trainstate.IsFile(dir+"/"+entry) {
			if n, err := strconv.Atoi(m[1]); err == nil && n > best {
				best, file = n, dir+"/"+entry
			}
		}
	}
	if file == "" {
		return nil, false
	}
	return onlyObject(file), true
}

// onlyObject returns the object in a file that has nothing else in it, or nil.
func onlyObject(path string) *jsontext.Object {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	values := jsontext.NewDecoder(text)
	v, err := values.Next()
	if err != nil {
		return nil
	}
	if _, err := values.Next(); !errors.Is(err, io.EOF) {
		return nil
	}
	o, _ := v.(*jsontext.Object)
	return o
}

// shipped says whether a round or an audit ended with SHIP, and if not, what it ended with.
func shipped(status *jsontext.Object) (instead string, ok bool) {
	if status.Get("outcome") == "ok" && status.Get("verdict") == "SHIP" {
		return "", true
	}
	if verdict := status.Get("verdict"); jsontext.Given(verdict) {
		return jsontext.Text(verdict), false
	}
	return jsontext.Text(status.Get("outcome")), false
}

// reviewProblem says why the review in a folder doesn't show a SHIP of all of it, or "" when it does. An
// error says that it couldn't be looked at, which is never a SHIP.
func reviewProblem(ctx context.Context, dir string, of reviewed) (string, error) {
	round, found := latestStatus(dir, "round")
	if !found {
		return "no plan review", nil
	}
	if round == nil {
		return "unreadable plan review status", nil
	}
	if instead, ok := shipped(round); !ok {
		return "plan review is " + instead, nil
	}
	diff, found := latestStatus(dir, "diff")
	if !found {
		return "no diff audit", nil
	}
	if diff == nil {
		return "unreadable diff audit status", nil
	}
	if instead, ok := shipped(diff); !ok {
		return "diff audit is " + instead, nil
	}
	if plan, ok := diff.Get("plan_sha").(string); !ok || plan == "" || round.Get("plan_sha") != plan {
		return "the plan changed after its review", nil
	}
	if diff.Get("dirty") != false {
		return "diff audit ran on uncommitted changes", nil
	}
	if head, ok := diff.Get("head").(string); !ok || head == "" || head != of.head {
		if !ok {
			head = "?"
		}
		return fmt.Sprintf("diff audit was of %s, PR head is %s", short(head), short(of.head)), nil
	}
	if problem, err := otherRepo(ctx, dir, of.repo); problem != "" || err != nil {
		return problem, err
	}
	if of.checkout == "" {
		return "", errNoCheckout
	}
	started, _ := diff.Get("base_commit").(string)
	if started == "" {
		return "diff audit has no base commit", nil
	}
	// With checkout.Ask, not Answer: git fails when it doesn't have a commit, and here that is a problem with
	// words of its own.
	base, ok, err := checkout.Ask(ctx, of.checkout, "merge-base", of.head, "refs/remotes/origin/"+of.branch)
	if err != nil {
		return "", err
	}
	if !ok {
		return fmt.Sprintf("can't find the PR's base in %s; fetch it", of.checkout), nil
	}
	if _, ok, err = checkout.Ask(ctx, of.checkout, "merge-base", "--is-ancestor", started, base); err != nil {
		return "", err
	}
	if !ok {
		return fmt.Sprintf("diff audit started at %s, after the PR's base", short(started)), nil
	}
	return "", nil
}

// otherRepo says that a review ran in a checkout of another repo, if its folder (often a worktree that is
// gone) is still there.
func otherRepo(ctx context.Context, dir, repo string) (string, error) {
	if _, err := os.Stat(dir + "/run.json"); errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	record := onlyObject(dir + "/run.json")
	if record == nil {
		return "unreadable review run record", nil
	}
	folder, _ := record.Get("repo").(string)
	if folder == "" {
		return "", nil
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return "", nil
	}
	ran, err := checkout.OriginOf(ctx, folder)
	if err == nil && ran != jsontext.Lower(repo) {
		return "review ran in a checkout of another repo", nil
	}
	return "", err
}

func short(commit string) string { return commit[:min(len(commit), 7)] }

// reviewVerdict returns the ID of the review that shows a SHIP of item n, or else why there is none.
func reviewVerdict(ctx context.Context, env run.Env, n int, of reviewed) (id, why string) {
	first := ""
	for k := range reviewLooks {
		id := refs.ReviewID(of.repo, n, k+1)
		for _, dir := range reviewDirs(env, id) {
			problem, err := reviewProblem(ctx, dir, of)
			switch {
			case errors.Is(err, errNoCheckout):
				problem = noCheckoutOf + of.repo
			case err != nil:
				problem = "couldn't check the review"
			case problem == "":
				return id, ""
			}
			if first == "" {
				first = problem + " (" + id + ")"
			}
		}
	}
	if first == "" {
		id := refs.ReviewID(of.repo, n, 1)
		first = "no rex-pair review found for " + id + nearMiss(ctx, env, id, of.repo)
	}
	return "", first
}

// nearMiss says that there is a review with -1 after an item's first ID, which has no suffix. It never counts: it
// can be one of another repo's, such as app-9 for item 9 of app. One that is known to be isn't named.
func nearMiss(ctx context.Context, env run.Env, id, repo string) string {
	for _, dir := range reviewDirs(env, id+"-1") {
		if problem, err := otherRepo(ctx, dir, repo); problem == "" && err == nil {
			return "; there is a " + id + "-1, but the first review's ID has no suffix"
		}
	}
	return ""
}

const noCheckoutOf = "no local checkout of "

// RunReviewProblem prints why the review in a folder doesn't show a SHIP of a whole release branch, or nothing
// when it does. It fails when it couldn't look. It is for depart, which is shell until #100 (run_problem in
// lib/hopper/cmd_train.sh).
func RunReviewProblem(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 5 {
		return env.Fail(run.Usage, "train-review-problem takes the review's folder, owner/repo, the head, the default branch and a checkout.")
	}
	of := reviewed{repo: args[1], head: args[2], branch: args[3], checkout: args[4]}
	problem, err := reviewProblem(ctx, args[0], of)
	if errors.Is(err, errNoCheckout) {
		problem, err = noCheckoutOf+of.repo, nil
	}
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if problem == "" {
		return run.OK
	}
	return say(env, problem)
}
