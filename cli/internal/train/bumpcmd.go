package train

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

const bumpUsage = "usage: hopper train bump OWNER/REPO PR --train ID --reason TEXT"

func bumpCommand(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() { // first, as need_basics was
		return env.Fail(run.Error, noGH)
	}
	var repo, pr, id, reason string
	for len(args) > 0 {
		switch arg := args[0]; {
		case arg == "--train" || arg == "--reason":
			if len(args) < 2 {
				return env.Fail(run.Usage, arg+" needs a value.")
			}
			if arg == "--train" {
				id = args[1]
			} else {
				reason = args[1]
			}
			args = args[2:]
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train bump: "+arg)
		default:
			switch {
			case repo == "":
				repo = arg
			case pr == "":
				pr = arg
			default:
				return env.Fail(run.Usage, bumpUsage)
			}
			args = args[1:]
		}
	}
	if !refs.ValidRepo(repo) || pr == "" || id == "" || reason == "" {
		return env.Fail(run.Usage, bumpUsage)
	}
	if !digits.MatchString(pr) {
		return env.Fail(run.Usage, "PR is a number: "+pr)
	}
	if !trainID.MatchString(id) {
		return env.Fail(run.Usage, "a train ID looks like 20261210-1: "+id)
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	repo = jsontext.Lower(repo)
	h, err := holdRepo(ctx, env, repo, "bump")
	if err == nil {
		err = h.bumpCar(id, pr, reason)
		h.lock.drop()
	}
	return lanes.Exit(ctx, env, err)
}

// bumpCar sends car pr of train id back to its lane, and notes it in the train's state.
func (h *held) bumpCar(id, pr, reason string) error {
	h.about(id)
	st, err := h.state(id)
	if err != nil {
		return err
	}
	var car *jsontext.Object
	for _, v := range listOf(st, "cars") {
		if c := objectOf(v); car == nil && equal(c.Get("number"), json.Number(pr)) {
			car = c
		}
	}
	if car == nil {
		return lanes.Fail(run.Error, h.repo+"#"+pr+" isn't a car of train "+id+".")
	}
	h.notify = jsontext.Child(jsontext.Child(st, "settings"), "notify").Get("push") != false
	code := "conductor"
	if beforeCI(st) {
		code = "review"
	}
	if err := h.bumpFrom(id, car, reason, reason, code, nil); err != nil {
		return err
	}
	if err := h.editState(h.dir+"/runs/"+id+"/state.json", func(now *jsontext.Object) {
		var b jsontext.Object
		b.Set("pr", car.Get("pr"))
		b.Set("item", car.Get("item"))
		b.Set("reason", reason)
		bumped, _ := now.Get("bumped").([]any)
		now.Set("bumped", append(bumped, &b))
	}); err != nil {
		return err
	}
	return h.say("bumped " + h.repo + "#" + pr + " from train " + id)
}
