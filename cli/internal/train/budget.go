package train

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
)

const budgetUsage = "usage: hopper train budget OWNER/REPO (N | --clear)"

// budget is hopper train budget: fewer trains today than the settings allow. Its file has the number and
// the day it is for; depart reads it in shell until #100 (budget_today in lib/hopper/cmd_depart.sh).
func budget(args []string, env run.Env) int {
	repo, n, reset := "", "", false
	for _, arg := range args {
		switch {
		case arg == "--clear":
			reset = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train budget: "+arg)
		case repo == "":
			repo = arg
		case n == "":
			n = arg
		default:
			return env.Fail(run.Usage, budgetUsage)
		}
	}
	if !refs.ValidRepo(repo) {
		return env.Fail(run.Usage, budgetUsage)
	}
	if reset && n != "" {
		return env.Fail(run.Usage, "use either N or --clear.")
	}
	if !reset && !digits.MatchString(n) {
		if n == "" {
			n = "missing"
		}
		return env.Fail(run.Usage, "the budget is a number of trains: "+n)
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	repo = jsontext.Lower(repo)
	dir := state + "/trains/" + repo
	file := dir + "/budget"
	if reset {
		if !isFile(file) {
			return env.Fail(run.Nothing, repo+" has no budget override.")
		}
		if err := remove(file); err != nil {
			return env.Fail(run.Error, "can't remove "+file)
		}
		return say(env, repo+": today's budget is back to the settings' per_day")
	}
	text, err := os.ReadFile(dir + "/settings.json")
	if errors.Is(err, fs.ErrNotExist) {
		return env.Fail(run.Error, "no settings known for "+repo+" yet; run hopper train check "+repo+" first.")
	}
	unreadable := "the settings kept for " + repo + " can't be read; run hopper train check " + repo + " first."
	if err != nil {
		return env.Fail(run.Error, unreadable)
	}
	s, err := settings.Cached(string(text))
	if err != nil {
		return env.Fail(run.Error, unreadable)
	}
	per, ok := s.PerDay()
	if !ok {
		return env.Fail(run.Error, unreadable)
	}
	if count, err := strconv.Atoi(n); err != nil || count > per {
		return env.Fail(run.Error, fmt.Sprintf("the budget can only go down: %s's settings allow %d trains a day.", repo, per))
	}
	if err := files.Publish(file, n+" "+today(env, s)+"\n"); err != nil {
		return env.Fail(run.Error, "can't write "+file)
	}
	return say(env, repo+": at most "+n+" trains today (until local midnight)")
}

// today is the day now where the repo's deploy window is.
func today(env run.Env, s *settings.Settings) string {
	return env.Clock.Now().In(s.Zone()).Format(time.DateOnly)
}

// budgetToday returns how many trains may merge today: per_day, or less when train budget said so today.
// It is nil when the settings don't say.
func budgetToday(dir, day string, s *settings.Settings) any {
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

// trainsToday counts the trains that merged today.
func trainsToday(all []savedTrain, day string) int {
	n := 0
	for _, t := range all {
		if t.state != nil && t.state.Get("merged_day") == day {
			n++
		}
	}
	return n
}
