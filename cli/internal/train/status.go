package train

import (
	"context"
	"strings"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// status is hopper train status: each repo's trains from local state only, never from GitHub.
func status(ctx context.Context, args []string, env run.Env) int {
	repo, all, asJSON := "", false, false
	for _, arg := range args {
		switch {
		case arg == "--all":
			all = true
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train status: "+arg)
		case repo != "":
			return env.Fail(run.Usage, "train status takes one owner/repo.")
		case !refs.ValidRepo(arg):
			return env.Fail(run.Usage, "train status takes owner/repo: "+arg)
		default:
			repo = jsontext.Lower(arg)
		}
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	trains := state + "/trains"
	if repo == "" && !all {
		if repo, err = checkout.OriginOf(ctx, "."); err != nil {
			return env.Fail(run.Error, err.Error()+".")
		}
	}
	repos := []string{repo}
	if repo == "" {
		repos = trainstate.Enabled(trains)
	}
	code, found := run.OK, []any{}
	for _, repo := range repos {
		one, err := trainstate.Status(ctx, env, trains, repo)
		if err != nil { // the others are still worth showing
			code = env.Fail(run.Error, err.Error()+".")
			continue
		}
		if found = append(found, one); !asJSON {
			if said := say(env, statusText(one)); said != run.OK {
				return said
			}
		}
	}
	if asJSON && code == run.OK {
		return say(env, jsontext.Compact(found))
	}
	return code
}

// RunStatus prints the status of one repo as JSON. The map has it in Go now (internal/livemap);
// repo_status_json in lib/hopper/cmd_depart.sh still names it, until #100 removes that.
func RunStatus(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train-status takes one owner/repo.")
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	one, err := trainstate.Status(ctx, env, state+"/trains", jsontext.Lower(args[0]))
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	return say(env, jsontext.Compact(one))
}

// statusText is the line of a repo for people.
func statusText(o *jsontext.Object) string {
	text := func(o *jsontext.Object, key string) string { return jsontext.Text(o.Get(key)) }
	line := text(o, "repo") + ": "
	switch {
	case o.Get("enabled") != true:
		line += "not enabled"
	case o.Get("stopped") != nil:
		line += "STOPPED (" + text(jsontext.Child(o, "stopped"), "reason") + ")"
	default:
		line += "running"
	}
	if jsontext.Given(o.Get("window")) {
		if jsontext.Given(jsontext.Child(o, "window").Get("open")) {
			line += ", window open"
		} else {
			line += ", window closed"
		}
	}
	if o.Get("ready") != nil {
		line += ", " + text(o, "ready") + " ready"
	}
	if o.Get("open_train") != nil {
		open := jsontext.Child(o, "open_train")
		line += ", train " + text(open, "id") + " " + text(open, "phase")
		if open.Get("hold") == true {
			line += ": don't merge by hand now"
		}
	}
	if o.Get("last_train") != nil {
		last := jsontext.Child(o, "last_train")
		said := text(last, "status")
		if said == "shipped" && last.Get("merge_only") == true {
			said = "merged"
		}
		line += ", last " + text(last, "id") + " " + said
	}
	if o.Get("today") != nil {
		line += ", " + text(o, "today") + "/" + text(o, "budget") + " today"
	}
	return line
}
