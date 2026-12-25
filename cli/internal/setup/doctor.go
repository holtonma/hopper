package setup

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/mapserver"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// TrainCheck prints doctor's lines about one repo with release trains, and returns its exit code. The
// command table gives it: it is in internal/train.
type TrainCheck func(ctx context.Context, repo string, env run.Env) int

// RunDoctor is hopper doctor: is everything there that hopper needs. 1 when something is wrong; what is
// only good to know (the map, the trains' CI checks) never fails it.
func RunDoctor(ctx context.Context, args []string, env run.Env, trains TrainCheck) int {
	if missing := run.Basics(proc.Find); missing != "" {
		return env.Fail(run.Error, missing)
	}
	if len(args) > 0 {
		return env.Fail(run.Usage, "doctor takes no arguments.")
	}
	d := doctor{env: env}
	d.tool("gh", "gh is missing (https://cli.github.com)")
	d.tool("jq", "jq is missing (brew install jq)")
	// The map is optional, so this never fails doctor.
	home := env.Getenv("HOPPER_HOME")
	dir, err := mapserver.Dir(env)
	switch {
	case err == nil && !mapserver.Outdated(home, dir):
		d.ok("map (built)")
	case proc.Find("go"):
		d.ok("map (hopper map builds it)")
	default:
		d.line("note     hopper map needs Go (brew install go, or https://go.dev/dl)")
	}
	// This program runs, so it is built.
	d.ok("events and trains (built)")
	if d.bad {
		return run.Error
	}
	client := gh.New(env)
	if why := client.AuthProblem(ctx); why != "" {
		d.problem(why)
	} else {
		d.ok("gh auth (project scope)")
	}
	cfg, err := config.Load(env)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	if !cfg.HasProject() {
		d.problem("no project configured in " + cfg.File + ". Run: hopper init")
		return run.Error
	}
	project, err := cfg.Project()
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	d.ok("config: " + project.Owner + " project " + project.Number)
	quiet := env // doctor says it in its own words
	quiet.Stderr = io.Discard
	b, err := board.Load(ctx, quiet, gh.New(quiet), project)
	if err != nil {
		d.problem("can't read project " + project.Number + " of " + project.Owner + ". Run: hopper init")
		return run.Error
	}
	d.ok("project: " + b.URL + " (" + strconv.Itoa(len(b.Items)) + " items)")
	steps := plan(b)
	var todo []string
	for _, s := range steps {
		if s.Action != "ok" {
			todo = append(todo, s.Field)
		}
	}
	switch why := problems(steps); {
	case why != "":
		d.problem(why)
	case len(todo) > 0:
		d.problem("fields need setting up: " + strings.Join(todo, ", ") + ". Run: hopper init")
	default:
		d.ok("fields: Priority, Status, Queue")
	}
	// For each repo with release trains: does GitHub itself require its CI checks, and is perl here when its
	// settings need it? Never fails doctor.
	if state, err := env.StateDir(); err == nil {
		for _, repo := range trainstate.Enabled(state + "/trains") {
			if trains(ctx, repo, quiet) != run.OK {
				d.line(fmt.Sprintf("warning  %[1]s: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check %[1]s", repo))
			}
		}
	}
	if d.bad {
		return run.Error
	}
	return run.OK
}

type doctor struct {
	env run.Env
	bad bool
}

func (d *doctor) line(text string) { say(d.env, text) }

func (d *doctor) ok(what string) { d.line("ok       " + what) }

func (d *doctor) problem(what string) {
	d.line("problem  " + what)
	d.bad = true
}

func (d *doctor) tool(name, missing string) {
	if proc.Find(name) {
		d.ok(name)
	} else {
		d.problem(missing)
	}
}
