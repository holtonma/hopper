// Package desk is hopper desk: what the owner's desk needs to start from nothing, after a /clear or a
// restart. desk brief puts together where everything stands, on every configured machine, and changes
// nothing. desk note and desk cursor keep what only the desk knows: its notes, and how far in the events log
// it got. See "The owner's desk" in docs/conductor.md.
package desk

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/notes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Run is hopper desk. bin/hopper has the help, and the error for another subcommand.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		rest := args[1:]
		switch args[0] {
		case "brief":
			return runBrief(ctx, rest, env)
		case "note":
			return runNote(ctx, rest, env)
		case "cursor":
			return runCursor(ctx, rest, env)
		case "machine": // for desk brief on another machine; not in --help
			return runMachine(ctx, rest, env)
		}
	}
	return env.Fail(run.Usage, fmt.Sprintf("no such desk command: %q (see hopper desk --help)", args))
}

func runNote(ctx context.Context, args []string, env run.Env) int {
	dir, err := folder(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	return store(dir).Edit(ctx, args, env)
}

func store(dir string) notes.Store {
	return notes.Store{Dir: dir, What: "desk note", Command: "hopper desk note", List: "hopper desk brief lists them"}
}

// folder is where the desk keeps its notes and its cursor.
func folder(env run.Env) (string, error) {
	state, err := env.StateDir()
	return state + "/desk", err
}

// What another machine may take to answer, and each question to rex or rex-pair, in seconds.
const (
	waitName, waitDefault       = "HOPPER_DESK_WAIT", "30"
	rexWaitName, rexWaitDefault = "HOPPER_DESK_REX_WAIT", "10"
)

var wholeSeconds = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)

// seconds reads a wait from the environment. An error is the sentence for the user.
func seconds(env run.Env, name, otherwise string) (time.Duration, error) {
	text := env.Getenv(name)
	if text == "" {
		text = otherwise
	}
	n, err := strconv.Atoi(text)
	if err != nil || !wholeSeconds.MatchString(text) {
		return 0, fmt.Errorf("%s takes whole seconds: %s", name, text)
	}
	return time.Duration(n) * time.Second, nil
}

// runMachine is hopper desk machine: the state of this machine, for a brief on another one. That one shows
// the last line of what goes wrong.
func runMachine(ctx context.Context, args []string, env run.Env) int {
	if !slices.Equal(args, []string{"--json"}) {
		return env.Fail(run.Usage, "usage: hopper desk machine --json")
	}
	limit, err := seconds(env, rexWaitName, rexWaitDefault)
	if err != nil {
		return env.Fail(run.Error, err.Error()) // a 2 would tell the other machine that this hopper has no desk command
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	state, err := machine(ctx, env, limit)
	if stopped := lanes.Stopped(ctx); stopped != nil {
		return lanes.Exit(ctx, env, stopped)
	}
	if err != nil {
		env.Note(err.Error() + ".")
		return env.Fail(run.Error, "couldn't put together the state of this machine; "+whereToLook(env))
	}
	return say(env, jsontext.Compact(state)+"\n")
}

// whereToLook names the folders to check when this machine's state can't be read.
func whereToLook(env run.Env) string {
	state, err := env.StateDir()
	if err != nil {
		return err.Error() + "."
	}
	return "check " + state + "/trains and " + state + "/lanes."
}

func say(env run.Env, text string) int {
	if _, err := fmt.Fprint(env.Stdout, text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

// object is a JSON object of keys and their values, in that order.
func object(pairs ...any) *jsontext.Object {
	var o jsontext.Object
	for pair := range slices.Chunk(pairs, 2) {
		o.Set(pair[0].(string), pair[1])
	}
	return &o
}

// orNull is a text as a JSON value.
func orNull(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

// or returns the first value that jq takes as true, or the last one.
func or(values ...any) any {
	for _, v := range values {
		if jsontext.Given(v) {
			return v
		}
	}
	return values[len(values)-1]
}

// objects are the objects in a list.
func objects(v any) []*jsontext.Object {
	list, _ := v.([]any)
	var found []*jsontext.Object
	for _, v := range list {
		if o, ok := v.(*jsontext.Object); ok {
			found = append(found, o)
		}
	}
	return found
}
