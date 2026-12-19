package train

import (
	"fmt"
	"os"
	"regexp"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

var trainID = regexp.MustCompile(`^[0-9]{8}-[0-9]+$`)

// report is hopper train report: a train's report as depart wrote it, by default the latest.
func report(args []string, env run.Env) int {
	if len(args) == 0 || args[0] == "" || len(args) > 2 {
		return env.Fail(run.Usage, "usage: hopper train report OWNER/REPO [ID]")
	}
	if !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train report takes owner/repo: "+args[0])
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	repo, id := jsontext.Lower(args[0]), ""
	dir := state + "/trains/" + repo
	file := func(id string) string { return dir + "/runs/" + id + "/report.md" }
	if len(args) == 2 {
		id = args[1]
	}
	if id == "" {
		for _, one := range trainstate.IDs(dir) {
			if trainstate.IsFile(file(one)) {
				id = one
			}
		}
		if id == "" {
			return env.Fail(run.Nothing, repo+" has no train reports yet.")
		}
	}
	if !trainID.MatchString(id) {
		return env.Fail(run.Usage, "a train ID looks like 20261210-1: "+id)
	}
	if !trainstate.IsFile(file(id)) {
		return env.Fail(run.Nothing, "no report for train "+id+" of "+repo+".")
	}
	text, err := os.ReadFile(file(id))
	if err != nil {
		return env.Fail(run.Error, "can't read "+file(id)+"; check its permissions.")
	}
	if _, err := env.Stdout.Write(text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the report: %v.", err))
	}
	return run.OK
}
