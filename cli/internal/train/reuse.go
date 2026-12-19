package train

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// A train with one car whose release branch has exactly the car's files doesn't test them again (#329). That the
// car's required checks are green at its head is the gate's to say: it looks before the CI stop, and again before
// the merge.

// riding is a car as far as reuse needs it.
type riding struct {
	PR   string `json:"pr"`
	Head string `json:"head"`
}

var commitID = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// treeOf returns the tree of a commit, such as HEAD.
func treeOf(ctx context.Context, dir, commit string) (string, error) {
	tree, ok, err := checkout.Ask(ctx, dir, "rev-parse", "-q", "--verify", commit+"^{tree}")
	if err != nil {
		return "", err
	}
	if !ok || tree == "" {
		return "", fmt.Errorf("%s has no commit %s", dir, commit)
	}
	return tree, nil
}

// sameTree returns the tree that commit and the head of the only car share, or "" when they differ or there isn't
// exactly one car.
func sameTree(ctx context.Context, dir, commit string, cars []riding) (string, error) {
	if len(cars) != 1 {
		return "", nil
	}
	if !commitID.MatchString(cars[0].Head) {
		return "", errors.New("the car's head isn't a commit")
	}
	release, err := treeOf(ctx, dir, commit)
	if err != nil {
		return "", err
	}
	if car, err := treeOf(ctx, dir, cars[0].Head); err != nil || car != release {
		return "", err
	}
	return release, nil
}

// reused says which checks of the car a train built on base can take over, or is nil. The car must contain base:
// its CI ran on GitHub's merge of it with the default branch, which is the car's own tree only then.
func reused(ctx context.Context, dir, base string, cars []riding) (*jsontext.Object, error) {
	tree, err := sameTree(ctx, dir, "HEAD", cars)
	if tree == "" || err != nil {
		return nil, err
	}
	if _, ok, err := checkout.Ask(ctx, dir, "merge-base", "--is-ancestor", base, cars[0].Head); !ok || err != nil {
		return nil, err
	}
	var o jsontext.Object
	o.Set("pr", cars[0].PR)
	o.Set("head", cars[0].Head)
	o.Set("tree", tree)
	return &o, nil
}

// RunTests prints what assemble runs on the release branch that is checked out in a folder: {run, reused}. run has
// the settings' setup and tests, or only setup when the car's checks count for the tests. reused is nil, or {pr,
// head, tree, tests, ci}: the car with the same tree, and whether the tests and the wait for CI are skipped. Only a
// repo that has setup, even an empty one, skips tests: in others they may also prepare the folder for the hooks and
// the deploy. It is for assemble, which is shell until #100.
func RunTests(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 4 {
		return env.Fail(run.Usage, "train-tests takes the release folder, the base, the cars and the settings.")
	}
	var cars []riding
	if err := json.Unmarshal([]byte(args[2]), &cars); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the train's cars: %v.", err))
	}
	s := jsontext.ParseObject([]byte(args[3]))
	if s == nil {
		return env.Fail(run.Error, "can't read the train's settings.")
	}
	setup, _ := s.Get("setup").([]any)
	tests, _ := s.Get("tests").([]any)
	if len(tests) == 0 {
		return env.Fail(run.Error, "the train's settings have no tests.")
	}
	var same *jsontext.Object
	if jsontext.Child(s, "trains").Get("reuse_checks") != false {
		var err error
		if same, err = reused(ctx, args[0], args[1], cars); err != nil {
			env.Note(fmt.Sprintf("couldn't compare the train with its car, so the tests run: %v.", err))
		}
	}
	skip := same != nil && s.Has("setup")
	commands := append([]any{}, setup...)
	if !skip {
		commands = append(commands, tests...)
	}
	var o jsontext.Object
	o.Set("run", commands)
	o.Set("reused", nil)
	if same != nil {
		same.Set("tests", skip)
		same.Set("ci", false)
		o.Set("reused", same)
	}
	return say(env, jsontext.Compact(&o))
}

// RunReuseCI prints yes when a train needn't wait for the checks of its release PR, because its car's are of the
// same tree. Otherwise it prints nothing, and says why when the train could have been one. GitHub's own protection
// counts checks for each commit, so where it requires any, it refuses the merge until they ran on the release PR:
// the train waits for them. It is for depart, which is shell until #100.
func RunReuseCI(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 2 || !refs.ValidRepo(args[0]) || !trainID.MatchString(args[1]) {
		return env.Fail(run.Usage, "train-reuse-ci takes owner/repo and a train ID.")
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	why, err := whyWaitForCI(ctx, gh.New(env), args[0], state+"/trains/"+jsontext.Lower(args[0])+"/runs/"+args[1]+"/state.json")
	switch {
	case err != nil:
		env.Note(fmt.Sprintf("couldn't tell whether the car's checks count for train %s, so it waits for its own: %v.", args[1], err))
	case why == "":
		return say(env, "yes")
	case why != notReusable:
		env.Note(fmt.Sprintf("train %s has the same tree as its car, but waits for the checks of its own PR: %s.", args[1], why))
	}
	return run.OK
}

// notReusable is the reason for an ordinary train, which nobody has to hear.
const notReusable = "its checks aren't the car's"

func whyWaitForCI(ctx context.Context, client *gh.Client, repo, file string) (string, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return "", errors.New("can't read the train's state")
	}
	var train struct {
		Branch   string `json:"default_branch"`
		Worktree string
		Release  struct{ Head string }
		Cars     []riding
		Reused   *struct {
			Head    string
			Refused bool `json:"ci_refused"`
		} `json:"checks_reused"`
	}
	if json.Unmarshal(text, &train) != nil {
		return "", errors.New("can't read the train's state")
	}
	if train.Reused == nil || len(train.Cars) != 1 || train.Cars[0].Head != train.Reused.Head {
		return notReusable, nil
	}
	if train.Reused.Refused {
		return "GitHub refused to merge it without them", nil
	}
	if !commitID.MatchString(train.Release.Head) {
		return "", errors.New("the train's head isn't a commit")
	}
	if tree, err := sameTree(ctx, train.Worktree, train.Release.Head, train.Cars); tree == "" || err != nil {
		return notReusable, err
	}
	rules, err := client.RequiredByRules(ctx, repo, train.Branch)
	if err != nil {
		return "", fmt.Errorf("can't read GitHub's rules for %s", train.Branch)
	}
	classic, err := client.RequiredByProtection(ctx, repo, train.Branch)
	if err != nil {
		return "", fmt.Errorf("can't read GitHub's protection of %s", train.Branch)
	}
	if required := append(rules, classic...); len(required) > 0 {
		slices.Sort(required)
		return fmt.Sprintf("GitHub requires checks on %s (%s)", train.Branch, strings.Join(slices.Compact(required), ", ")), nil
	}
	return "", nil
}
