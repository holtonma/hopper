package setup

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// RunInit is hopper init: find the project by its title, or create it, give it the fields hopper needs,
// and write it into the config.
func RunInit(ctx context.Context, args []string, env run.Env) int {
	if missing := run.Basics(proc.Find); missing != "" {
		return env.Fail(run.Error, missing)
	}
	owner, title := "", "Hopper"
	for len(args) > 0 {
		switch args[0] {
		case "--owner", "--title":
			if len(args) < 2 {
				return env.Fail(run.Usage, args[0]+" needs a value.")
			}
			if args[0] == "--owner" {
				owner = args[1]
			} else {
				title = args[1]
			}
			args = args[2:]
		default:
			return env.Fail(run.Usage, "unknown option for init: "+args[0]+" (see hopper init --help)")
		}
	}
	if title == "" {
		return env.Fail(run.Usage, "--title can't be empty.")
	}
	client := gh.New(env)
	if why := client.AuthProblem(ctx); why != "" {
		return env.Fail(run.Error, why)
	}
	cfg, err := config.Load(env)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	if owner == "" {
		owner, _ = cfg.Get("owner")
	}
	if owner == "" {
		if owner, err = client.Viewer(ctx); err != nil {
			return env.Fail(run.Error, "can't tell who you are on GitHub. Pass --owner.")
		}
	}
	found, err := client.Owner(ctx, owner)
	if err != nil {
		return env.Fail(run.Error, "can't find the GitHub user or organization "+owner+".")
	}
	number := 0
	for _, p := range found.Projects {
		if p.Title == title && (number == 0 || p.Number < number) {
			number = p.Number
		}
	}
	if number == 0 {
		if found.ID == "" {
			return env.Fail(run.Error, "can't find the GitHub user or organization "+owner+".")
		}
		if number, err = client.CreateProject(ctx, found.ID, title); err != nil || number == 0 {
			return env.Fail(run.Error, "couldn't create the project \""+title+"\" for "+owner+".")
		}
		say(env, fmt.Sprintf("created project \"%s\" (#%d) for %s", title, number, owner))
	} else {
		say(env, fmt.Sprintf("found project \"%s\" (#%d) of %s", title, number, owner))
	}
	project := config.Project{Owner: owner, Number: strconv.Itoa(number)}
	b, err := board.Load(ctx, env, client, project)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	steps := plan(b)
	if why := problems(steps); why != "" {
		return env.Fail(run.Error, why+" Nothing was changed.")
	}
	for _, s := range steps {
		switch s.Action {
		case "create":
			if client.CreateField(ctx, b.ProjectID, s.Field, s.Type, s.Options) != nil {
				return env.Fail(run.Error, "couldn't create the "+s.Field+" field.")
			}
			say(env, "created field "+s.Field)
		case "add":
			if client.UpdateOptions(ctx, s.ID, s.Options) != nil {
				return env.Fail(run.Error, "couldn't add options to the "+s.Field+" field.")
			}
			say(env, "added to "+s.Field+": "+strings.Join(s.Missing, ", "))
		}
	}
	if err := cfg.WriteProject(project.Owner, project.Number); err != nil {
		return env.Fail(run.Error, err.Error())
	}
	say(env, "ready: "+b.URL)
	say(env, "config: "+cfg.File)
	return run.OK
}

// say prints a line of what the command did.
func say(env run.Env, line string) {
	_, _ = fmt.Fprintln(env.Stdout, line) // there is nowhere to say that this failed
}
