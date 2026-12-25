package train

import (
	"context"
	"os"
	"slices"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// hopper train abandon and hopper train bump: the conductor gives up an open train, or sends one of its cars back to
// its lane. They were cmd_train_abandon and cmd_train_bump in lib/hopper/cmd_depart.sh: the same command line,
// messages, exit codes, events, state files and train lock, so depart, still in shell, goes on from what they leave.

// held is one train command at work on a repo: its trainOps, and the train lock when the repo has a folder.
type held struct {
	*trainOps
	lock *trainLock
}

// holdRepo takes the train lock of repo for doing, from before it reads any train's state until drop. A repo without
// a folder was never enabled and has no train: there is nothing to lock, and nothing is written.
func holdRepo(ctx context.Context, env run.Env, repo, doing string) (*held, error) {
	state, err := env.StateDir()
	if err != nil {
		return nil, lanes.Fail(run.Error, err.Error()+".")
	}
	h := &held{trainOps: &trainOps{ctx: ctx, env: env, client: gh.New(env), repo: repo, dir: state + "/trains/" + repo}}
	if info, err := os.Stat(h.dir); err != nil || !info.IsDir() {
		return h, nil
	}
	if h.lock, err = takeTrainLock(ctx, env, repo, h.dir, doing); err != nil {
		return nil, err
	}
	return h, nil
}

// about notes in the lock which train this is about.
func (h *held) about(id string) {
	if h.lock != nil {
		h.lock.note(h.ctx, id, os.Getpid())
	}
}

// state reads a train's state, or fails as state_read did. It is nil when it is there but isn't an object.
func (h *held) state(id string) (*jsontext.Object, error) {
	text, err := os.ReadFile(h.dir + "/runs/" + id + "/state.json")
	if err != nil {
		return nil, lanes.Fail(run.Error, "no train "+id+" for "+h.repo+".")
	}
	return jsontext.ParseObject(text), nil
}

// beforeCI says whether a train is at a stop before its CI: a car bumped there was sent back by its review.
func beforeCI(st *jsontext.Object) bool {
	return slices.Contains([]any{"assembled", "gate", "review"}, st.Get("phase"))
}

func abandonCommand(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() { // first, as need_basics was
		return env.Fail(run.Error, noGH)
	}
	if len(args) != 2 {
		return env.Fail(run.Usage, "usage: hopper train abandon OWNER/REPO ID")
	}
	if !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train abandon takes owner/repo: "+args[0])
	}
	if !trainID.MatchString(args[1]) {
		return env.Fail(run.Usage, "a train ID looks like 20261210-1: "+args[1])
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	repo, id := jsontext.Lower(args[0]), args[1]
	h, err := holdRepo(ctx, env, repo, "abandon")
	if err == nil {
		err = h.abandonOpen(id)
		h.lock.drop()
	}
	return lanes.Exit(ctx, env, err)
}

// abandonOpen abandons train id when it is open and hasn't merged.
func (h *held) abandonOpen(id string) error {
	h.about(id)
	st, err := h.state(id)
	if err != nil {
		return err
	}
	if st == nil { // jq said nothing, and why
		return nothing("train " + id + " of " + h.repo + " is already .")
	}
	if st.Get("status") != "open" {
		return nothing("train " + id + " of " + h.repo + " is already " + jsontext.Text(st.Get("status")) + ".")
	}
	if jsontext.Given(st.Get("merge")) || st.Get("phase") == "merge" {
		return lanes.Fail(run.Error, "train "+id+" has merged (or is merging); only hopper train depart "+h.repo+" can finish it.")
	}
	// The review sent it back when one of its own cars was bumped before CI. Those bumped while it was assembled never
	// were its cars.
	cause := "conductor"
	if beforeCI(st) {
		var cars []string
		for _, c := range listOf(st, "cars") {
			cars = append(cars, jsontext.Compact(objectOf(c).Get("pr")))
		}
		for _, b := range listOf(st, "bumped") {
			if slices.Contains(cars, jsontext.Compact(objectOf(b).Get("pr"))) {
				cause = "review"
			}
		}
	}
	if err := h.abandon(id, "abandoned by the conductor", cause); err != nil {
		return err
	}
	return h.say("abandoned train " + id + " of " + h.repo)
}

// say prints an answer.
func (h *held) say(text string) error {
	if code := say(h.env, text); code != run.OK {
		return lanes.Fail(code, "")
	}
	return nil
}
