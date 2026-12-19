package trainstate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
)

var digits = regexp.MustCompile(`^[0-9]+$`)

// holding are the stops at which a train is merging or has merged: the owner must not merge by hand then.
var holding = []string{"merge", "deploy", "verify", "checks", "revert"}

// Status returns the status of a repo, which is in lower case. The window is the one now, by the
// settings that the last check kept, as are today and budget.
func Status(ctx context.Context, env run.Env, trains, repo string) (*jsontext.Object, error) {
	dir := trains + "/" + repo
	all := Read(dir)
	var open, last any
	damaged := false // the last one that isn't open; an older one changes nothing
	for _, t := range all {
		switch {
		case !t.Open():
			if damaged = t.State == nil; !damaged {
				last = lastTrain(t.State)
			}
		case open == nil:
			open = openTrain(t.State)
		}
	}
	if damaged {
		return nil, fmt.Errorf("can't read the train state of %s in %s; look for a damaged state.json under its runs folder", repo, dir)
	}
	check := ReadObject(dir + "/last-check.json")
	if check == nil {
		check = &jsontext.Object{}
	}
	var merged, budget any
	window := check.Get("window")
	s, err := CachedSettings(dir)
	if err == nil {
		day := Today(env, s)
		merged, budget = Merged(all, day), Budget(dir, day, s)
	}
	// When the last check found the settings broken, the kept ones are out of date: its window stands.
	if !errors.Is(err, settings.ErrNoZone) && Empty(check.Get("settings_errors")) {
		w := settings.Window{Reason: "couldn't work out the deploy window"}
		if err == nil {
			w = s.Window(env.Clock.Now())
		}
		window = WindowJSON(w)
	}
	var o jsontext.Object
	o.Set("repo", repo)
	o.Set("enabled", IsFile(dir+"/enabled"))
	o.Set("stopped", Stopped(trains, dir))
	o.Set("window", window)
	o.Set("ready", check.Get("ready"))
	o.Set("checked_at", check.Get("checked_at"))
	o.Set("open_train", open)
	o.Set("working", Working(ctx, dir))
	o.Set("last_train", last)
	o.Set("today", merged)
	o.Set("budget", budget)
	return &o, nil
}

// CachedSettings returns the settings that the last check kept.
func CachedSettings(dir string) (*settings.Settings, error) {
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
	o.Set("release_pr", jsontext.Child(state, "release").Get("pr"))
	// Once a merge-only train's checks proved nothing, the owner may have to merge the fix.
	o.Set("hold", state.Get("unchecked") == nil && slices.Contains(holding, phase))
	o.Set("merge_only", NoDeploy(state))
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
		if at := state.Get(key); jsontext.Given(at) {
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
	o.Set("merge_only", NoDeploy(state))
	o.Set("cause", cause)
	return &o
}

// NoDeploy says whether a train's repo has nowhere to deploy.
func NoDeploy(state *jsontext.Object) bool {
	return jsontext.Child(jsontext.Child(state, "settings"), "deploy").Get("none") == true
}

func WindowJSON(w settings.Window) any {
	var reason any
	if !w.Open {
		reason = w.Reason
	}
	var o jsontext.Object
	o.Set("open", w.Open)
	o.Set("reason", reason)
	return &o
}

// Empty says whether there is nothing in a list, or no list.
func Empty(v any) bool {
	list, ok := v.([]any)
	return !jsontext.Given(v) || ok && len(list) == 0
}

// Today is the day now where the repo's deploy window is.
func Today(env run.Env, s *settings.Settings) string {
	return env.Clock.Now().In(s.Zone()).Format(time.DateOnly)
}

// Budget returns how many trains may merge today: per_day, or less when train budget said so today.
// It is nil when the settings don't say.
func Budget(dir, day string, s *settings.Settings) any {
	per, ok := s.PerDay()
	if !ok {
		return nil
	}
	if text, err := os.ReadFile(dir + "/budget"); err == nil {
		line, _, _ := strings.Cut(string(text), "\n")
		if words := strings.Fields(line); len(words) == 2 && words[1] == day && digits.MatchString(words[0]) {
			if n, err := strconv.Atoi(words[0]); err == nil && n < per {
				return n
			}
		}
	}
	return per
}

// Merged counts the trains that merged today.
func Merged(all []Saved, day string) int {
	n := 0
	for _, t := range all {
		if t.State != nil && t.State.Get("merged_day") == day {
			n++
		}
	}
	return n
}
