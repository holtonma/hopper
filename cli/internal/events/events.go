// Package events is hopper's events log: one JSON line per thing the owner may want to hear about
// (a train shipped, a car bumped, an item parked, ...). The /conductor and /desk sessions read it
// with hopper events and push it to the owner's phone.
//
// It is a record, never the basis for a decision: anyone can append to it, and a forged line must
// not cause more than a false notification. So this package gives other packages Append and the
// command, and no way to read the log.
package events

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	every     = 2 * time.Second
	deskFresh = 65 * time.Minute // the desk waits for an hour at a time
)

func logFile(env run.Env) (string, error) { return stateFile(env, "events.jsonl") }

func deskFile(env run.Env) (string, error) { return stateFile(env, "desk.alive") }

func stateFile(env run.Env, name string) (string, error) {
	dir, err := env.StateDir()
	return dir + "/" + name, err // as text, like StateDir
}

// folder returns the folder of a path from stateFile, as it is written there.
func folder(path string) string { return path[:strings.LastIndexByte(path, '/')] }

type mode int

const (
	list mode = iota
	showEnd
	showDesk
)

type options struct {
	mode        mode
	since, wait int64
	filter      filter
	json, desk  bool
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// parse reads the arguments in order. problem is a usage error's message, or empty.
func parse(args []string) (o options, problem string) {
	for len(args) > 0 {
		switch arg := args[0]; arg {
		case "--since", "--wait", "--repo", "--kind", "--as":
			if len(args) < 2 {
				return o, arg + " needs a value."
			}
			if problem := o.set(arg, args[1]); problem != "" {
				return o, problem
			}
			args = args[2:]
		case "--json":
			o.json = true
			args = args[1:]
		case "--end", "--desk-alive":
			if len(args) > 1 {
				return o, arg + " goes on its own."
			}
			o.mode = showEnd
			if arg == "--desk-alive" {
				o.mode = showDesk
			}
			return o, ""
		default:
			return o, "unknown option for events: " + arg + " (see hopper --help)"
		}
	}
	return o, ""
}

// set takes one option with its value, or returns what is wrong with it.
func (o *options) set(name, value string) (problem string) {
	switch name {
	case "--since":
		if !digits.MatchString(value) {
			return "--since takes a line number: " + value
		}
		o.since = number(value)
	case "--wait":
		if !digits.MatchString(value) {
			return "--wait takes seconds: " + value
		}
		o.wait = number(value)
	case "--repo":
		if !refs.ValidRepo(value) {
			return "--repo takes owner/repo: " + value
		}
		o.filter.repo = strings.ToLower(value)
	case "--kind":
		o.filter.kinds = nil
		if value != "" {
			o.filter.kinds = strings.Split(value, ",")
		}
	case "--as":
		if value != "desk" {
			return "--as takes desk."
		}
		o.desk = true
	}
	return ""
}

// number returns a value of digits; one too large is as good as the largest.
func number(value string) int64 {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return math.MaxInt64
	}
	return n
}

// Run is hopper events.
func Run(ctx context.Context, args []string, env run.Env) int {
	o, problem := parse(args)
	if problem != "" {
		return env.Fail(run.Usage, problem)
	}
	path, err := logFile(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	code := run.OK
	switch o.mode {
	case showDesk:
		if !deskAlive(env) {
			return run.Error
		}
	case showEnd:
		err = printEnd(env, path)
	default:
		code, err = o.list(ctx, env, path)
	}
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	return code
}

func printEnd(env run.Env, path string) error {
	end, exists, err := count(path)
	if err != nil {
		return err
	}
	out := strconv.FormatInt(end, 10) + "\n"
	if exists {
		out += "\n" // as it has always been: wc's line end and one more
	}
	_, err = fmt.Fprint(env.Stdout, out)
	return err
}

// list prints the events after o.since, waiting for one up to o.wait seconds.
func (o options) list(ctx context.Context, env run.Env, path string) (int, error) {
	if o.desk {
		if err := markDesk(env); err != nil {
			env.Note("couldn't mark the desk as running.")
		}
	}
	start := env.Clock.Now().Unix()
	since := o.since
	// When this pane's session asks for a fresh context, its waits end, or they would wake the new one. A
	// request that was there before this wait doesn't count: if it is stuck, no wait would last.
	asked := refreshAsked(env)
	for {
		end, text, err := after(path, since)
		if err != nil {
			return run.Error, err
		}
		found, _ := o.filter.events(text)
		left := o.wait - (env.Clock.Now().Unix() - start)
		if !asked && refreshAsked(env) {
			left = 0
		}
		if len(found) > 0 || left <= 0 {
			if err := o.print(env.Stdout, end, found); err != nil {
				return run.Error, err
			}
			if len(found) == 0 {
				return run.Nothing, nil
			}
			return run.OK, nil
		}
		since = max(since, end) // only new lines can match from here on
		pause := every
		if left < int64(every/time.Second) {
			pause = time.Duration(left) * time.Second
		}
		if err := env.Clock.Sleep(ctx, pause); err != nil {
			return run.Error, fmt.Errorf("the wait for events was stopped: %w", err)
		}
		if o.desk {
			// The first mark said so if this can't work.
			_ = markDesk(env)
		}
	}
}

func refreshAsked(env run.Env) bool {
	block := env.Getenv("REX_BLOCK")
	if block == "" {
		return false
	}
	_, err := os.Stat(env.RefreshFile(block))
	return err == nil
}

// markDesk notes that a desk session is listening now. Like touch, it needs no right to write in a
// file that is there.
func markDesk(env run.Env) error {
	path, err := deskFile(env)
	if err != nil {
		return err
	}
	now := env.Clock.Now()
	if err := os.Chtimes(path, now, now); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(folder(path), 0o777); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	return errors.Join(file.Close(), os.Chtimes(path, now, now))
}

// deskAlive says whether a desk session marked itself a short while ago.
func deskAlive(env run.Env) bool {
	path, err := deskFile(env)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && env.Clock.Now().Sub(info.ModTime()) < deskFresh
}

// DisplayPath is where the log is, for the map's server alone: it shows the log, and decides nothing
// from it. cli/rules_test.go lets only the map hand it on.
func DisplayPath(env run.Env) (string, error) { return logFile(env) }
