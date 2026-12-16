package train

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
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
		if repo, err = originOf(ctx, "."); err != nil {
			return env.Fail(run.Error, err.Error()+".")
		}
	}
	repos := []string{repo}
	if repo == "" {
		repos = enabledRepos(trains)
	}
	code, found := run.OK, []any{}
	for _, repo := range repos {
		one, err := repoStatus(ctx, env, trains, repo)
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

// RunStatus prints the status of one repo as JSON, for the map and the desk, which are still shell
// (repo_status_json in lib/hopper/cmd_depart.sh).
func RunStatus(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train-status takes one owner/repo.")
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	one, err := repoStatus(ctx, env, state+"/trains", jsontext.Lower(args[0]))
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	return say(env, jsontext.Compact(one))
}

// originOf returns the repo of a folder's origin on GitHub, in lower case, or "".
func originOf(ctx context.Context, dir string) (string, error) {
	url, ok, err := checkout.Ask(ctx, dir, "config", "--get", "remote.origin.url")
	if !ok || err != nil {
		return "", err
	}
	return jsontext.Lower(checkout.Origin(url)), nil
}

// holding are the stops at which a train is merging or has merged: the owner must not merge by hand then.
var holding = []string{"merge", "deploy", "verify", "checks", "revert"}

// repoStatus returns the status of a repo, which is in lower case. The window is the one now, by the
// settings that the last check kept, as are today and budget.
func repoStatus(ctx context.Context, env run.Env, trains, repo string) (*jsontext.Object, error) {
	dir := trains + "/" + repo
	all := readTrains(dir)
	var open, last any
	damaged := false // the last one that isn't open; an older one changes nothing
	for _, t := range all {
		switch {
		case !t.open():
			if damaged = t.state == nil; !damaged {
				last = lastTrain(t.state)
			}
		case open == nil:
			open = openTrain(t.state)
		}
	}
	if damaged {
		return nil, fmt.Errorf("can't read the train state of %s in %s; look for a damaged state.json under its runs folder", repo, dir)
	}
	check := readObject(dir + "/last-check.json")
	if check == nil {
		check = &jsontext.Object{}
	}
	var merged, budget any
	window := check.Get("window")
	s, err := cachedSettings(dir)
	if err == nil {
		day := today(env, s)
		merged, budget = trainsToday(all, day), budgetToday(dir, day, s)
	}
	// When the last check found the settings broken, the kept ones are out of date: its window stands.
	if !errors.Is(err, settings.ErrNoZone) && empty(check.Get("settings_errors")) {
		w := settings.Window{Reason: "couldn't work out the deploy window"}
		if err == nil {
			w = s.Window(env.Clock.Now())
		}
		window = windowJSON(w)
	}
	var o jsontext.Object
	o.Set("repo", repo)
	o.Set("enabled", isFile(dir+"/enabled"))
	o.Set("stopped", stopped(trains, dir))
	o.Set("window", window)
	o.Set("ready", check.Get("ready"))
	o.Set("checked_at", check.Get("checked_at"))
	o.Set("open_train", open)
	o.Set("working", working(ctx, dir))
	o.Set("last_train", last)
	o.Set("today", merged)
	o.Set("budget", budget)
	return &o, nil
}

// cachedSettings returns the settings that the last check kept.
func cachedSettings(dir string) (*settings.Settings, error) {
	text, err := os.ReadFile(dir + "/settings.json")
	if err != nil {
		return nil, settings.ErrNoZone // no check yet
	}
	return settings.Cached(string(text))
}

func openTrain(state *jsontext.Object) any {
	phase, _ := state.Get("phase").(string)
	var o jsontext.Object
	o.Set("id", state.Get("id"))
	o.Set("phase", state.Get("phase"))
	o.Set("release_pr", child(state, "release").Get("pr"))
	// Once a merge-only train's checks proved nothing, the owner may have to merge the fix.
	o.Set("hold", state.Get("unchecked") == nil && slices.Contains(holding, phase))
	o.Set("merge_only", noDeploy(state))
	return &o
}

func lastTrain(state *jsontext.Object) any {
	numbers := []any{}
	cars, _ := state.Get("cars").([]any)
	for _, v := range cars {
		if car, ok := v.(*jsontext.Object); ok {
			numbers = append(numbers, car.Get("number"))
		}
	}
	when := state.Get("updated")
	for _, key := range []string{"merged_at", "shipped_at"} { // the last one counts most
		if at := state.Get(key); given(at) {
			when = at
		}
	}
	var cause any
	if state.Get("status") == "abandoned" {
		cause = state.Get("abandoned_for")
	}
	var o jsontext.Object
	o.Set("id", state.Get("id"))
	o.Set("status", state.Get("status"))
	o.Set("merge", state.Get("merge"))
	o.Set("cars", numbers)
	o.Set("when", when)
	o.Set("merge_only", noDeploy(state))
	o.Set("cause", cause)
	return &o
}

// noDeploy says whether a train's repo has nowhere to deploy.
func noDeploy(state *jsontext.Object) bool {
	return child(child(state, "settings"), "deploy").Get("none") == true
}

func windowJSON(w settings.Window) any {
	var reason any
	if !w.Open {
		reason = w.Reason
	}
	var o jsontext.Object
	o.Set("open", w.Open)
	o.Set("reason", reason)
	return &o
}

// empty says whether there is nothing in a list, or no list.
func empty(v any) bool {
	list, ok := v.([]any)
	return !given(v) || ok && len(list) == 0
}

// statusText is the line of a repo for people.
func statusText(o *jsontext.Object) string {
	text := func(o *jsontext.Object, key string) string { return jsontext.Text(o.Get(key)) }
	line := text(o, "repo") + ": "
	switch {
	case o.Get("enabled") != true:
		line += "not enabled"
	case o.Get("stopped") != nil:
		line += "STOPPED (" + text(child(o, "stopped"), "reason") + ")"
	default:
		line += "running"
	}
	if given(o.Get("window")) {
		if given(child(o, "window").Get("open")) {
			line += ", window open"
		} else {
			line += ", window closed"
		}
	}
	if o.Get("ready") != nil {
		line += ", " + text(o, "ready") + " ready"
	}
	if o.Get("open_train") != nil {
		open := child(o, "open_train")
		line += ", train " + text(open, "id") + " " + text(open, "phase")
		if open.Get("hold") == true {
			line += ": don't merge by hand now"
		}
	}
	if o.Get("last_train") != nil {
		last := child(o, "last_train")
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
