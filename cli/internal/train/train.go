// Package train has the release-train commands that have moved from shell: hopper train validate,
// window and settings, the registry and the kill switch (enable, disable, stop and start), and what
// shows a repo's trains: status, report, budget and statusline. The others are still in lib/hopper/cmd_train.sh and cmd_depart.sh.
package train

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
)

// Run is hopper train, for the subcommands that go_command in lib/hopper/go.sh names.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		switch args[0] {
		case "validate":
			return validate(ctx, args[1:], env)
		case "window":
			return window(args[1:], env)
		case "settings":
			return committed(ctx, args[1:], env)
		case "enable", "disable", "stop", "start":
			return toggle(ctx, args[0], args[1:], env)
		case "status":
			return status(ctx, args[1:], env)
		case "report":
			return report(args[1:], env)
		case "budget":
			return budget(args[1:], env)
		case "statusline":
			return statusline(ctx, env)
		}
	}
	return env.Fail(run.Usage, fmt.Sprintf("this program has no such train command: %q. Use hopper itself (see hopper train --help).", args))
}

// RunErrors prints every problem with the settings on stdin, and nothing for valid ones. It is for
// the shell commands that check a repo's settings (settings_errors in lib/hopper/cmd_train.sh).
func RunErrors(_ context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "train-settings-errors reads the settings on stdin, and takes no arguments.")
	}
	text, err := io.ReadAll(env.Stdin)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the settings on stdin: %v.", err))
	}
	if _, problems := settings.Parse(string(text)); len(problems) > 0 {
		return say(env, lines(problems))
	}
	return run.OK
}

// RunBlock prints the command texts that the guard reserves for train depart, from the settings on
// stdin. It is for the shell's gate, which refreshes a repo's list (block_strings in
// lib/hopper/cmd_train.sh).
func RunBlock(_ context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "train-block reads the settings on stdin, and takes no arguments.")
	}
	text, err := io.ReadAll(env.Stdin)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the settings on stdin: %v.", err))
	}
	s, problems := settings.Parse(string(text))
	if len(problems) > 0 {
		return env.Fail(run.Error, "the settings on stdin aren't valid; check them with hopper train validate.")
	}
	return say(env, s.Block())
}

// say prints an answer.
func say(env run.Env, text string) int {
	if _, err := fmt.Fprintln(env.Stdout, text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

// lines are problems as a text, one on each line.
func lines(problems []string) string {
	return strings.TrimRight(strings.ReplaceAll(strings.Join(problems, "\n"), "\x00", ""), "\n")
}

func validate(ctx context.Context, args []string, env run.Env) int {
	file, asJSON := "", false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train validate: "+arg)
		case file != "":
			return env.Fail(run.Usage, "train validate takes one file.")
		default:
			file = arg
		}
	}
	if file == "" {
		top, err := proc.Run(ctx, proc.Cmd{Name: "git", Args: []string{"rev-parse", "--show-toplevel"}, Timeout: time.Minute})
		if err != nil {
			return env.Fail(run.Usage, "not in a git checkout; give the settings file: hopper train validate FILE")
		}
		file = filepath.Join(strings.TrimRight(string(top), "\n"), gh.SettingsPath)
	}
	if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
		return env.Fail(run.Error, "no settings file at "+file+". Write one; see docs/conductor.md.")
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return env.Fail(run.Error, "can't read "+file)
	}
	_, problems := settings.Parse(string(text))
	code, answer := run.OK, "ok"
	if len(problems) > 0 {
		code, answer = run.Error, lines(problems)
	}
	if asJSON {
		answer = verdict(problems)
	}
	if said := say(env, answer); said != run.OK {
		return said
	}
	return code
}

// verdict is the answer of validate --json.
func verdict(problems []string) string {
	found := []any{}
	for line := range strings.SplitSeq(lines(problems), "\n") {
		if line != "" {
			found = append(found, line)
		}
	}
	var o jsontext.Object
	o.Set("ok", len(problems) == 0)
	o.Set("errors", found)
	return jsontext.Indent(&o)
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// The last second of the last year that the date command can tell, on Linux and macOS.
const lastSecond = 67768036191676799

func window(args []string, env run.Env) int {
	file, at := "", ""
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		switch {
		case arg == "--at":
			if len(args) == 0 {
				return env.Fail(run.Usage, "--at needs a time in epoch seconds.")
			}
			at, args = args[0], args[1:]
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train window: "+arg)
		case file != "":
			return env.Fail(run.Usage, "train window takes one file.")
		default:
			file = arg
		}
	}
	if file == "" || at == "" {
		return env.Fail(run.Usage, "usage: hopper train window FILE --at EPOCH")
	}
	if !digits.MatchString(at) {
		return env.Fail(run.Usage, "--at takes epoch seconds: "+at)
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return env.Fail(run.Error, "can't read "+file)
	}
	s, problems := settings.Parse(string(text))
	if len(problems) > 0 {
		return env.Fail(run.Error, "the settings in "+file+" aren't valid; run hopper train validate "+file)
	}
	seconds, err := strconv.ParseInt(at, 10, 64)
	if err != nil || seconds > lastSecond {
		return env.Fail(run.Error, "couldn't work out the deploy window.")
	}
	return say(env, s.Window(time.Unix(seconds, 0)).String())
}

// committed prints the settings on the default branch at GitHub, when they are valid.
func committed(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, "gh is needed (https://cli.github.com).")
	}
	repo, asJSON := "", false
	for _, arg := range args {
		switch {
		case arg == "--json":
			asJSON = true
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train settings: "+arg)
		case repo != "":
			return env.Fail(run.Usage, "train settings takes one owner/repo.")
		default:
			repo = arg
		}
	}
	client := gh.New(env)
	if repo == "" {
		var err error
		if repo, err = client.CurrentRepo(ctx); err != nil || repo == "" {
			return env.Fail(run.Usage, "not in a GitHub repo; give it: hopper train settings OWNER/REPO")
		}
	}
	if !refs.ValidRepo(repo) {
		return env.Fail(run.Usage, "train settings takes owner/repo: "+repo)
	}
	branch, err := client.DefaultBranch(ctx, repo)
	if err != nil {
		return env.Fail(run.Error, "can't read "+repo+"'s default branch. Check the repo name and gh auth status.")
	}
	text, err := client.SettingsFile(ctx, repo, branch)
	if errors.Is(err, gh.ErrMissing) {
		return env.Fail(run.Error, repo+" has no "+gh.SettingsPath+" on "+branch+". Write one; see docs/conductor.md.")
	} else if err != nil {
		return env.Fail(run.Error, "can't read "+gh.SettingsPath+" from "+repo+". Check gh auth status and try again.")
	}
	s, problems := settings.Parse(text)
	if len(problems) > 0 {
		// There is nowhere left to say that this failed.
		_, _ = fmt.Fprintln(env.Stderr, lines(problems))
		return env.Fail(run.Error, "the settings on "+repo+"'s "+branch+" aren't valid; fix them and commit.")
	}
	if asJSON {
		var o jsontext.Object
		o.Set("repo", repo)
		o.Set("branch", branch)
		o.Set("settings", s.Resolved())
		return say(env, jsontext.Indent(&o))
	}
	lanes := s.Lanes()
	return say(env, fmt.Sprintf("%s (%s): valid; lanes %s, reviewers %s", repo, branch, lanes.Count, strings.Join(lanes.Reviewers, ", ")))
}
