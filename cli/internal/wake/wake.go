// Package wake is hopper wake: it resumes Claude sessions (lanes, conductors, the desk) that stopped at
// a usage limit, once the limit resets. Panes are Rex blocks. A launchd agent, a systemd user timer or
// cron runs hopper wake run every 5 minutes. It is local only, and never asks GitHub.
package wake

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/restart"
	"github.com/holtonma/hopper/cli/internal/run"
)

// rexLimit is how long rex may take in wake run and register. With one that hangs, the other panes still
// get their turn.
const rexLimit = 30 * time.Second

// Run is hopper wake, for the subcommands that go_command in lib/hopper/go.sh names.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		rest := args[1:]
		switch args[0] {
		case "register":
			return register(ctx, rest, env)
		case "unregister":
			return unregister(rest, env)
		case "list":
			return list(rest, env)
		case "run":
			return runPass(ctx, rest, env)
		case "refresh":
			return refresh(ctx, rest, env)
		case "log":
			return showLog(rest, env)
		case "install":
			return install(ctx, rest, env)
		case "uninstall":
			return uninstall(ctx, rest, env)
		}
	}
	return env.Fail(run.Usage, fmt.Sprintf("this program has no such wake command: %q. Use hopper itself (see hopper wake --help).", args))
}

// say prints an answer.
func say(env run.Env, text string) int {
	return print(env, text+"\n")
}

func print(env run.Env, text string) int {
	if _, err := io.WriteString(env.Stdout, text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func register(ctx context.Context, args []string, env run.Env) int {
	role, block := "", env.Getenv("REX_BLOCK")
	for len(args) > 0 {
		switch args[0] {
		case "--role":
			if len(args) < 2 {
				return env.Fail(run.Usage, "--role needs lane, conductor or desk.")
			}
			role = args[1]
		case "--block":
			if len(args) < 2 {
				return env.Fail(run.Usage, "--block needs a Rex block ID.")
			}
			block = args[1]
		default:
			return env.Fail(run.Usage, "unknown option for wake register: "+args[0])
		}
		args = args[2:]
	}
	if role != "lane" && role != "conductor" && role != "desk" {
		return env.Fail(run.Usage, "wake register needs --role lane, conductor or desk.")
	}
	if block == "" || !proc.Find("rex") {
		return env.Fail(run.Nothing, "resume after limits needs rex: run this session in a Rex pane (REX_BLOCK), or pass --block.")
	}
	repo := jsontext.Lower(currentRepo(ctx))
	if _, problem := panes.Capture(ctx, block, rexLimit); problem != nil {
		if problem.NotFound {
			return env.Fail(run.Error, fmt.Sprintf("Rex can't find %s; run this in the session's own pane or pass its --block.", block))
		}
		return env.Fail(run.Error, fmt.Sprintf("couldn't read %s with rex (%s); try again.", block, problem.Text))
	}
	here, err := os.Getwd()
	if err == nil {
		here, err = filepath.EvalSymlinks(here)
	}
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't tell which folder this is: %v.", err))
	}
	dir, err := panes.Dir(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return env.Fail(run.Error, "can't create "+dir)
	}
	var pane jsontext.Object
	pane.Set("block", block)
	pane.Set("role", role)
	pane.Set("repo", nil)
	of := ""
	if repo != "" {
		pane.Set("repo", repo)
		of = " for " + repo
	}
	pane.Set("dir", here)
	pane.Set("registered", env.Clock.Now().UTC().Format(time.RFC3339))
	pane.Set("paused", nil)
	file := panes.File(dir, block)
	if err := files.Publish(file, jsontext.Indent(&pane)+"\n"); err != nil {
		return env.Fail(run.Error, "can't write "+file)
	}
	// The context that asked for it is gone, or has started again.
	if err := drop(env.RefreshFile(block)); err != nil {
		env.Note(fmt.Sprintf("can't remove the old refresh of %s (%v); delete it.", block, err))
	}
	if role != "desk" {
		recorded := repo
		if lane := jsontext.Lower(env.Getenv("REX_PAIR_LANE_REPO")); role == "lane" && lane != "" {
			recorded = lane
		}
		if note := restart.Note(ctx, env, role, block, recorded, ""); note != "" {
			env.Note(note)
		}
	}
	return say(env, fmt.Sprintf("registered %s as a %s%s; hopper wake run resumes it after a usage limit", block, role, of))
}

// currentRepo is the owner/repo of the folder we are in, or "" when it has none on GitHub.
func currentRepo(ctx context.Context) string {
	url, err := proc.Run(ctx, proc.Cmd{Name: "git", Args: []string{"config", "--get", "remote.origin.url"}, Timeout: time.Minute})
	if err != nil {
		return ""
	}
	return checkout.Origin(strings.TrimRight(string(url), "\n"))
}

func unregister(args []string, env run.Env) int {
	block := env.Getenv("REX_BLOCK")
	for len(args) > 0 {
		if args[0] != "--block" {
			return env.Fail(run.Usage, "unknown option for wake unregister: "+args[0])
		}
		if len(args) < 2 {
			return env.Fail(run.Usage, "--block needs a Rex block ID.")
		}
		block, args = args[1], args[2:]
	}
	if block == "" {
		return env.Fail(run.Usage, "wake unregister needs --block (or REX_BLOCK).")
	}
	dir, err := panes.Dir(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	file := panes.File(dir, block)
	if !isFile(file) {
		return env.Fail(run.Nothing, block+" isn't registered.")
	}
	if err := os.Remove(file); err != nil {
		return env.Fail(run.Error, "can't remove "+file)
	}
	if err := restart.DropBlock(env, block); err != nil {
		env.Note(fmt.Sprintf("can't remove the record that hopper up keeps of %s (%v); delete it.", block, err))
	}
	if err := drop(env.RefreshFile(block)); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("unregistered %s, but can't remove its refresh: %v.", block, err))
	}
	return say(env, "unregistered "+block)
}

func list(args []string, env run.Env) int {
	asJSON := len(args) > 0 && args[0] == "--json"
	if len(args) > 0 && !asJSON {
		return env.Fail(run.Usage, "usage: hopper wake list [--json]")
	}
	registered, err := panes.Registered(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	all := []any{}
	var lines strings.Builder
	for _, one := range registered {
		all = append(all, one.JSON)
		if pane, ok := one.JSON.(*jsontext.Object); ok {
			line := paneLine(pane)
			if one.Refresh {
				line += "  refresh waiting"
			}
			lines.WriteString(line + "\n")
		}
	}
	if asJSON {
		return say(env, jsontext.Compact(all))
	}
	return print(env, lines.String())
}

func paneLine(pane *jsontext.Object) string {
	line := jsontext.Text(pane.Get("block")) + "  " + jsontext.Text(pane.Get("role"))
	if repo := pane.Get("repo"); jsontext.Given(repo) {
		line += "  " + jsontext.Text(repo)
	}
	if paused, ok := pane.Get("paused").(*jsontext.Object); ok {
		line += "  paused until " + jsontext.Text(paused.Get("reset_local"))
		if jsontext.Given(paused.Get("sent")) {
			line += " (continue sent)"
		}
	}
	return line
}

// ---- the log -----------------------------------------------------------------------------

func logFile(env run.Env) (string, error) {
	state, err := env.StateDir()
	return filepath.Join(state, "wake.log"), err
}

var lineCount = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)

// showLog prints the last lines of the log, so that a session never has to name its path (the guard
// protects that folder).
func showLog(args []string, env run.Env) int {
	n := 20
	if len(args) > 0 {
		if len(args) != 2 || args[0] != "-n" || !lineCount.MatchString(args[1]) {
			return env.Fail(run.Usage, "usage: hopper wake log [-n N] (N is a number of lines, 1 or more)")
		}
		n, _ = strconv.Atoi(args[1]) // six digits at most
	}
	file, err := logFile(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if info, err := os.Stat(file); err != nil || info.Size() == 0 {
		return env.Fail(run.Nothing, "the wake log is empty; hopper wake install starts the agent that writes it.")
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the wake log: %v.", err))
	}
	lines := strings.SplitAfter(string(text), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return print(env, strings.Join(lines[max(0, len(lines)-n):], ""))
}
