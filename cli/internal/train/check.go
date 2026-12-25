package train

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
)

// check is hopper train check: may a train depart, and which cars are ready for one? It exits 1 when none may, and 3
// when no car is ready.
func check(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	repo, asJSON := "", false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train check: "+arg)
		case repo != "":
			return env.Fail(run.Usage, "train check takes one owner/repo.")
		case !refs.ValidRepo(arg):
			return env.Fail(run.Usage, "train check takes owner/repo: "+arg)
		default:
			repo = arg
		}
	}
	if repo == "" {
		var err error
		if repo, err = gh.New(env).CurrentRepo(ctx); err != nil || repo == "" {
			return env.Fail(run.Usage, "not in a GitHub checkout; use hopper train check owner/repo")
		}
	}
	g, err := runGate(ctx, env, repo)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	var warnings []string
	if g.settings != nil {
		warnings = protectionWarnings(ctx, g.client, repo, g.branch, g.settings.Required())
	}
	answer := g.checkText(warnings)
	if asJSON {
		o := g.answer()
		o.Set("warnings", list(warnings))
		answer = jsontext.Indent(o)
	}
	if said := say(env, answer); said != run.OK {
		return said
	}
	switch {
	case len(g.problems) > 0:
		return run.Error
	case g.ready() == 0:
		return run.Nothing
	}
	return run.OK
}

// checkText is the answer of train check for people.
func (g *gate) checkText(warnings []string) string {
	text := fmt.Sprintf("%s: ok to depart; %d of %d cars ready", g.repo, g.ready(), len(g.cars))
	if len(g.problems) > 0 {
		text = g.repo + ": not ok to depart: " + strings.Join(g.problems, "; ")
	}
	for _, warning := range warnings {
		text += "\nwarning: " + warning
	}
	for _, c := range g.cars {
		text += "\n" + c.checkText()
	}
	return text
}

// RunDoctor prints the lines of hopper doctor about a repo with release trains: does GitHub itself require its CI
// checks, and is perl here when its settings need it? It never fails for what it finds. hopper doctor
// (internal/setup) runs it for each repo with trains.
func RunDoctor(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train-doctor takes one owner/repo.")
	}
	repo := args[0]
	quiet := env // the line says it
	quiet.Stderr = io.Discard
	client := gh.New(quiet)
	var s *settings.Settings
	branch, err := client.DefaultBranch(ctx, repo)
	if err == nil && branch != "" {
		if text, err := client.SettingsFile(ctx, repo, branch); err == nil {
			s, _ = settings.Parse(text)
		}
	}
	if s == nil {
		return say(env, fmt.Sprintf("warning  %[1]s: couldn't read its train settings, so not checked whether GitHub requires its CI checks. Run: hopper train check %[1]s", repo))
	}
	found := protectionWarnings(ctx, client, repo, branch, s.Required())
	text := "ok       " + repo + ": GitHub requires its CI checks on " + branch
	if len(found) > 0 {
		text = "warning  " + repo + ": " + strings.Join(found, "\nwarning  "+repo+": ")
	}
	if perl := perlProblem(s); perl != "" {
		text += "\nwarning  " + repo + ": " + perl
	}
	return say(env, text)
}
