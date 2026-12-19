package train

import (
	"context"
	"os"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/notes"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// note is hopper train note: the standing notes of a repo's conductor. They outlive its context.
func note(ctx context.Context, args []string, env run.Env) int {
	if len(args) == 0 || !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, `usage: hopper train note OWNER/REPO ["TEXT" | --done N]`)
	}
	repo := jsontext.Lower(args[0])
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	command := "hopper train note " + repo
	kept := notes.Store{Dir: state + "/trains/" + repo, What: "train note", Command: command, List: command + " lists them"}
	if info, err := os.Stat(kept.Dir); err != nil || !info.IsDir() {
		return env.Fail(run.Error, repo+" has no trains; the owner turns them on with hopper train enable "+repo+".")
	}
	if len(args) > 1 {
		return kept.Edit(ctx, args[1:], env)
	}
	found, err := kept.Read()
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	if len(found) == 0 {
		return env.Fail(run.Nothing, "no notes for "+repo+".")
	}
	var text []string
	for _, one := range found {
		text = append(text, jsontext.Text(one.Get("n"))+". "+jsontext.Text(one.Get("text"))+" ("+jsontext.Text(one.Get("at"))+")")
	}
	return say(env, lines(text))
}
