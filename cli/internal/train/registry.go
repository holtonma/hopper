package train

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
)

// The registry of enabled repos, and the kill switch. The paths are joined as text, not with
// filepath.Join, which takes a .. after a link for the wrong folder: depart, in shell, and the guard
// must find what is written here.

// target is what enable, disable, stop and start are about.
type target struct {
	repo   string // as it was written, or empty for all
	reason string
	trains string // the folder of all that hopper keeps about trains
}

// dir returns the folder that the files are in. Repos are in lower case, as GitHub ignores case.
func (t target) dir() string {
	if t.repo == "" {
		return t.trains
	}
	return t.trains + "/" + jsontext.Lower(t.repo)
}

// stopFile is there while departures are stopped.
func (t target) stopFile() string {
	if t.repo == "" {
		return t.dir() + "/stop-all"
	}
	return t.dir() + "/stop"
}

func (t target) String() string {
	if t.repo == "" {
		return "all repos"
	}
	return t.repo
}

// parseTarget reads the arguments of one of the four. problem is a usage error's message, or empty.
func parseTarget(what string, args []string) (t target, problem string) {
	all := false
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--all":
			all = true
		case arg == "--reason":
			if len(args) == 0 {
				return t, "--reason needs text."
			}
			t.reason, args = args[0], args[1:]
		case strings.HasPrefix(arg, "-"):
			return t, "unknown option for train " + what + ": " + arg
		case t.repo != "":
			return t, "train " + what + " takes one owner/repo."
		case !refs.ValidRepo(arg):
			return t, "train " + what + " takes owner/repo: " + arg
		default:
			t.repo = arg
		}
	}
	switch what {
	case "enable", "disable":
		if all || t.reason != "" || t.repo == "" {
			return t, "usage: hopper train " + what + " OWNER/REPO"
		}
	case "stop":
		if t.repo == "" && !all {
			return t, "usage: hopper train stop (OWNER/REPO | --all) [--reason TEXT]"
		}
	default:
		if t.reason != "" || t.repo == "" && !all {
			return t, "usage: hopper train start (OWNER/REPO | --all)"
		}
	}
	if all && t.repo != "" {
		return t, "use either OWNER/REPO or --all."
	}
	return t, ""
}

// toggle is hopper train enable, disable, stop and start.
func toggle(ctx context.Context, what string, args []string, env run.Env) int {
	if what == "enable" && !gh.Installed() {
		return env.Fail(run.Error, "gh is needed (https://cli.github.com).")
	}
	t, problem := parseTarget(what, args)
	if problem != "" {
		return env.Fail(run.Usage, problem)
	}
	state, err := env.StateDir()
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	t.trains = state + "/trains"
	switch what {
	case "enable":
		return t.enable(ctx, env)
	case "disable":
		return t.disable(env)
	case "stop":
		return t.stop(ctx, env)
	default:
		return t.start(ctx, env)
	}
}

func (t target) enable(ctx context.Context, env run.Env) int {
	client := gh.New(env)
	branch, err := client.DefaultBranch(ctx, t.repo)
	if err != nil {
		return env.Fail(run.Error, "can't read "+t.repo+"'s default branch. Check the repo and gh auth status.")
	}
	text, err := client.SettingsFile(ctx, t.repo, branch)
	if errors.Is(err, gh.ErrMissing) {
		return env.Fail(run.Error, t.repo+" has no "+gh.SettingsPath+" on "+branch+". Commit one first; see docs/conductor.md.")
	} else if err != nil {
		return env.Fail(run.Error, "couldn't read "+gh.SettingsPath+" from "+t.repo+". Check your network and gh auth status.")
	}
	s, problems := settings.Parse(text)
	if len(problems) > 0 {
		return env.Fail(run.Error, fmt.Sprintf("%s's %s on %s isn't valid: %s",
			t.repo, gh.SettingsPath, branch, strings.ReplaceAll(lines(problems), "\n", ";")))
	}
	dir := t.dir()
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return env.Fail(run.Error, "can't create "+dir)
	}
	block := s.Block()
	if block != "" {
		block += "\n"
	}
	// block first: the guard must never see an enabled repo without its block list.
	for _, file := range []struct{ path, text string }{{dir + "/block", block}, {dir + "/enabled", branch + "\n"}} {
		if err := files.Publish(file.path, file.text); err != nil {
			return env.Fail(run.Error, "can't write "+file.path)
		}
	}
	if said := say(env, fmt.Sprintf("enabled %s (default branch %s)", t.repo, branch)); said != run.OK {
		return said
	}
	return t.sayCheckout(ctx, env)
}

// sayCheckout says where the repo's trains will be built, so a wrong checkout is noticed now.
func (t target) sayCheckout(ctx context.Context, env run.Env) int {
	cfg, err := config.Load(env)
	if err != nil {
		return t.noCheckout(env, err.Error())
	}
	quiet := env // a note about which checkout it took doesn't belong here
	quiet.Stderr = io.Discard
	dir, err := checkout.Find(ctx, quiet, cfg, t.repo)
	if errors.Is(err, checkout.ErrNone) {
		return say(env, fmt.Sprintf("no local checkout found: clone %s, or set checkout.%s=<dir> in %s, before its first train.",
			t.repo, t.repo, cfg.File))
	} else if err != nil {
		return t.noCheckout(env, err.Error())
	}
	if strings.Contains(dir, "\n") {
		// The shell commands can't use it: cut short, it can be the folder of another repo.
		return t.noCheckout(env, "the checkout of "+t.repo+" has a line end in its path, which hopper can't use; rename the folder.")
	}
	if said := say(env, "checkout: "+dir+"\nrelease folder: "+dir+"-train"); said != run.OK {
		return said
	}
	if why := releaseFolderProblem(t.dir(), jsontext.Lower(t.repo), dir, cfg.File); why != "" {
		env.Note(why)
	}
	return run.OK
}

func (t target) noCheckout(env run.Env, why string) int {
	env.Note(why)
	return say(env, "couldn't look for the local checkout: fix what hopper where "+t.repo+" says, before its first train.")
}

func (t target) disable(env run.Env) int {
	dir := t.dir()
	if !isFile(dir + "/enabled") {
		return env.Fail(run.Nothing, t.repo+" isn't enabled.")
	}
	// enabled first: the guard must never see an enabled repo without its block list.
	for _, path := range []string{dir + "/enabled", dir + "/block"} {
		if err := remove(path); err != nil {
			return env.Fail(run.Error, "can't remove "+path)
		}
	}
	return say(env, "disabled "+t.repo)
}

// stop is the kill switch. cmd_train_stop in lib/hopper/cmd_train.sh is the same, for when this
// program can't run: cli_stop in lib/hopper/go.sh takes this one's word only when it exits 0 and its
// answer starts with "stopped".
func (t target) stop(ctx context.Context, env run.Env) int {
	dir, file := t.dir(), t.stopFile()
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return env.Fail(run.Error, "can't create "+dir)
	}
	reason, why := "stopped", ""
	if t.reason != "" {
		reason, why = t.reason, ": "+t.reason
	}
	if err := files.Publish(file, reason+"\n"+env.Clock.Now().UTC().Format("2006-01-02T15:04:05Z")+"\n"); err != nil {
		return env.Fail(run.Error, "can't write "+file)
	}
	var more jsontext.Object
	more.Set("reason", "manual")
	events.Append(ctx, env, events.Event{
		Kind: "stopped", Repo: jsontext.Lower(t.repo),
		Text: fmt.Sprintf("departures stopped for %s: %s", t, reason), More: &more,
	})
	return say(env, "stopped "+t.String()+why)
}

func (t target) start(ctx context.Context, env run.Env) int {
	file := t.stopFile()
	if !isFile(file) {
		return env.Fail(run.Nothing, t.String()+" wasn't stopped.")
	}
	if err := remove(file); err != nil {
		return env.Fail(run.Error, "can't remove "+file)
	}
	notify := false
	events.Append(ctx, env, events.Event{
		Kind: "started", Repo: jsontext.Lower(t.repo),
		Text: "departures may resume for " + t.String(), Notify: &notify,
	})
	return say(env, "started "+t.String()+" (departures may resume)")
}

// remove deletes a file, if it is there.
func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
