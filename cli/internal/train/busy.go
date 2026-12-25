package train

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// Who is working: hopper map moves only what a process is working on now. So assemble keeps a record,
// <repo dir>/busy.<pid>.json, and writes a quiet busy or idle event whenever it changes. One record per process: a
// second command in the repo can't touch the record of the one at work. None of this ever fails a train. train_busy
// in lib/hopper/cmd_depart.sh is the same, for depart until #345.

type busy struct {
	env   run.Env
	repo  string
	dir   string // the repo's folder
	file  string // "" until the first say
	since string
	train string
	lock  *trainLock
}

// stamp is a time as the state files have it.
func stamp(env run.Env) string { return env.Clock.Now().UTC().Format("2006-01-02T15:04:05Z") }

// alive says whether the process of a busy record still runs: the same one, not another with its pid.
func alive(ctx context.Context, file string) bool {
	record := trainstate.ReadObject(file)
	if record == nil {
		return false
	}
	pid, ok := record.Get("pid").(json.Number)
	started, _ := record.Get("started").(string)
	return ok && trainstate.WholePid.MatchString(pid.String()) && lock.Alive(pid.String()) && started != "" &&
		started == trainstate.ProcessStarted(ctx, pid.String())
}

// say says what this process does for a train, from now until it ends. testing has the numbers of the PRs whose
// tests run now.
func (b *busy) say(ctx context.Context, train, text string, testing []int) {
	if b.file == "" {
		for _, name := range trainstate.Shown(b.dir) {
			if f := b.dir + "/" + name; strings.HasPrefix(name, "busy.") && strings.HasSuffix(name, ".json") &&
				trainstate.IsFile(f) && !alive(ctx, f) {
				_ = os.Remove(f)
			}
		}
		b.file = b.dir + "/busy." + strconv.Itoa(os.Getpid()) + ".json"
		b.since = stamp(b.env)
	}
	b.train = train // assemble may have to give its train another number
	b.lock.note(ctx, train, os.Getpid())
	numbers := []any{}
	for _, n := range testing {
		numbers = append(numbers, json.Number(strconv.Itoa(n)))
	}
	var o jsontext.Object
	o.Set("train", train)
	o.Set("doing", "assemble")
	o.Set("since", b.since)
	o.Set("testing", numbers)
	o.Set("pid", json.Number(strconv.Itoa(os.Getpid())))
	o.Set("started", trainstate.ProcessStarted(ctx, strconv.Itoa(os.Getpid())))
	_ = files.Publish(b.file, jsontext.Compact(&o)+"\n")
	quiet := false
	events.Append(ctx, b.env, events.Event{Kind: "busy", Repo: b.repo, Text: text, Train: train, Notify: &quiet})
}

// end ends the record, for a process that said something.
func (b *busy) end(ctx context.Context) {
	if b == nil || b.file == "" {
		return
	}
	_ = os.Remove(b.file)
	quiet := false
	events.Append(ctx, b.env, events.Event{Kind: "idle", Repo: b.repo, Text: "train " + b.train + ": hopper stopped working on it",
		Train: b.train, Notify: &quiet})
}
