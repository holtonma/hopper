// Package slotrun is hopper slot: run a heavy command in one of the machine's build slots (internal/slots), and say
// who holds them and who waits.
package slotrun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slots"
)

const (
	// runLimit is how long a command may run in a slot before it is stopped.
	runLimit = 24 * time.Hour
	stopWait = 10 * time.Second
)

const (
	usage       = "usage: hopper slot run -- COMMAND [ARG...] | hopper slot status [--json]"
	runUsage    = "usage: hopper slot run -- COMMAND [ARG...]; put -- before the command."
	statusUsage = "usage: hopper slot status [--json]"
)

// Run is hopper slot.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) == 0 {
		return env.Fail(run.Usage, usage)
	}
	switch args[0] {
	case "run":
		return runIn(ctx, args[1:], env)
	case "status":
		return status(args[1:], env)
	}
	return env.Fail(run.Usage, "unknown slot command: "+args[0]+" ("+usage+")")
}

// runIn is hopper slot run -- COMMAND: it waits for a slot, then runs the command in it and ends as the command did.
func runIn(ctx context.Context, args []string, env run.Env) int {
	if len(args) < 2 || args[0] != "--" {
		return env.Fail(run.Usage, runUsage)
	}
	words := args[1:]
	dir, err := os.Getwd()
	if err != nil {
		return env.Fail(run.Error, "can't tell which folder this is; cd into one and run it again.")
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	waited := false
	slot, err := slots.Take(ctx, env, slots.Request{Who: lanes.Name("", env.Getenv), Command: run.OneLine(strings.Join(words, " ")), Dir: dir},
		func(s slots.Status, ahead int) {
			waited = true
			env.Note(fmt.Sprintf("waiting for a build slot: %d of %d in use, %d ahead of you (hopper slot status shows who).",
				s.InUse(), s.Limit, ahead))
		})
	if err != nil {
		return failed(ctx, env, err)
	}
	if waited {
		env.Note(fmt.Sprintf("got build slot %d.", slot.N))
	}
	// This program starts the command (slot-exec), as a train's tests start with train-exec: hopper holds the slot
	// until the command ends.
	_, err = proc.Run(ctx, proc.Cmd{
		Name: "hopper", Self: true, Args: append([]string{"slot-exec", "--"}, words...), Dir: dir,
		Stdin: env.Stdin, Stdout: env.Stdout, Stderr: env.Stderr, Env: []string{slots.EnvName + "=" + strconv.Itoa(slot.N)},
		Timeout: runLimit, Stop: stopWait,
	})
	if released := slot.Release(); released != nil {
		env.Note(released.Error() + ".")
	}
	if stopped := lanes.Stopped(ctx); stopped != nil {
		return lanes.Exit(ctx, env, stopped)
	}
	if code, ok := proc.ExitCode(err); ok {
		return code
	}
	if err != nil {
		return env.Fail(run.Error, run.OneLine(err.Error())+"; run it again.")
	}
	return run.OK
}

// failed is the exit of a slot that couldn't be taken: 130 or 143 for a signal, else 1 with the reason.
func failed(ctx context.Context, env run.Env, err error) int {
	if stopped := lanes.Stopped(ctx); stopped != nil {
		return lanes.Exit(ctx, env, stopped)
	}
	return env.Fail(run.Error, err.Error()+".")
}

// status is hopper slot status [--json].
func status(args []string, env run.Env) int {
	asJSON := false
	for _, a := range args {
		if a != "--json" {
			return env.Fail(run.Usage, statusUsage)
		}
		asJSON = true
	}
	s, err := slots.Read(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	var out string
	if asJSON {
		out = jsontext.Indent(statusJSON(s)) + "\n"
	} else {
		out = statusText(s)
	}
	if _, err := fmt.Fprint(env.Stdout, out); err != nil {
		return run.Error
	}
	return run.OK
}

func statusJSON(s slots.Status) *jsontext.Object {
	var o jsontext.Object
	o.Set("limit", s.Limit)
	o.Set("in_use", s.InUse())
	list := []any{}
	for _, slot := range s.Slots {
		var one jsontext.Object
		one.Set("slot", slot.N)
		one.Set("free", slot.Free)
		if slot.Holder != nil {
			record(&one, *slot.Holder, s.Now)
		}
		list = append(list, &one)
	}
	o.Set("slots", list)
	waiting := []any{}
	for i, w := range s.Waiting {
		var one jsontext.Object
		one.Set("place", i+1)
		record(&one, w, s.Now)
		waiting = append(waiting, &one)
	}
	o.Set("waiting", waiting)
	return &o
}

func record(o *jsontext.Object, r slots.Record, now int64) {
	o.Set("pid", r.Pid)
	o.Set("who", r.Who)
	o.Set("train", r.Train)
	o.Set("command", r.Command)
	o.Set("dir", r.Dir)
	o.Set("since", r.Since)
	o.Set("seconds", max(0, now-r.Since))
}

func statusText(s slots.Status) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Build slots: %d of %d in use, %d waiting.\n", s.InUse(), s.Limit, len(s.Waiting))
	for _, slot := range s.Slots {
		switch {
		case slot.Free:
			fmt.Fprintf(&b, "  slot %d  free\n", slot.N)
		case slot.Holder == nil:
			fmt.Fprintf(&b, "  slot %d  held\n", slot.N)
		default:
			fmt.Fprintf(&b, "  slot %d  %s\n", slot.N, line(*slot.Holder, s.Now))
		}
	}
	if len(s.Waiting) > 0 {
		b.WriteString("Waiting:\n")
		for i, w := range s.Waiting {
			fmt.Fprintf(&b, "  %d. %s\n", i+1, line(w, s.Now))
		}
	}
	return b.String()
}

// line is a holder or a waiter on one line: who, for how long, what, where.
func line(r slots.Record, now int64) string {
	who := r.Who
	if who == "" {
		who = "pid " + strconv.Itoa(r.Pid)
	}
	return fmt.Sprintf("%s  %s  %s  (%s)", who, took(max(0, now-r.Since)), r.Command, r.Dir)
}

// took is a number of seconds, as 45s, 12m or 2h05m.
func took(seconds int64) string {
	switch {
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%3600/60)
}

// RunExec is slot-exec -- WORD...: the start of a command that hopper slot run runs in a slot. It becomes the
// command, found on PATH, in hopper's environment but for what only hopper's own program gets.
func RunExec(_ context.Context, args []string, env run.Env) int {
	if len(args) < 2 || args[0] != "--" {
		return env.Fail(run.Usage, "slot-exec takes -- and a command.")
	}
	words := args[1:]
	wd, err := os.Getwd()
	if err != nil {
		return env.Fail(run.Error, "can't tell which folder the command would run in; run it again.")
	}
	file := proc.LookIn(env.Getenv("PATH"), wd, words[0])
	if file == "" {
		_, _ = fmt.Fprintf(env.Stderr, "hopper: %s: command not found\n", words[0])
		return 127
	}
	// HOPPER_HOME is for hopper's own program alone (cli_exec in lib/hopper/go.sh).
	err = proc.Exec(file, words, proc.Without(os.Environ(), proc.HopperOnly...))
	_, _ = fmt.Fprintf(env.Stderr, "hopper: %s: %v\n", words[0], err)
	if errors.Is(err, syscall.ENOENT) { // a path with a / that isn't there, as bash says
		return 127
	}
	return 126
}
