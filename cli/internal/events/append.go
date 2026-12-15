package events

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
)

const lockLimit = 9 * time.Second

// Event is one line to add to the log. Empty fields are written as null.
type Event struct {
	Kind, Repo, Ref, Text, Train string
	Notify                       *bool // left out of the line when nil
	// More has the fields that only some events have, such as reason. They come last; one named as
	// a field above is left out.
	More *jsontext.Object
}

// line returns the event as its line of the log.
func (ev Event) line(at time.Time) string {
	orNull := func(s string) any {
		if s == "" {
			return nil
		}
		return clean(s)
	}
	var o jsontext.Object
	o.Set("time", at.UTC().Format("2006-01-02T15:04:05Z"))
	o.Set("kind", clean(ev.Kind))
	o.Set("repo", orNull(ev.Repo))
	o.Set("ref", orNull(ev.Ref))
	o.Set("text", clean(ev.Text))
	o.Set("train", orNull(ev.Train))
	if ev.Notify != nil {
		o.Set("notify", *ev.Notify)
	}
	if ev.More != nil {
		for _, key := range ev.More.Keys() {
			if key != "notify" && !o.Has(key) {
				o.Set(key, ev.More.Get(key))
			}
		}
	}
	return jsontext.Compact(&o) + "\n"
}

func clean(s string) string { return string(jsontext.Clean([]byte(s))) }

// Append adds an event to the log. It never fails its caller: a problem is a note on stderr.
func Append(ctx context.Context, env run.Env, ev Event) {
	if err := appendLine(ctx, env, ev); err != nil {
		env.Note(fmt.Sprintf("couldn't record the %s event%s.", ev.Kind, err))
	}
}

// appendLine's errors are the end of Append's sentence.
func appendLine(ctx context.Context, env run.Env, ev Event) (err error) {
	path, err := logFile(env)
	if err != nil {
		return fmt.Errorf(": %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return fmt.Errorf(" (no folder for %s)", path)
	}
	// So that two writers never mix their lines.
	held, err := lock.Take(ctx, env.Clock, path+".lock", lockLimit)
	if err != nil {
		return fmt.Errorf(" (can't lock %s.lock)", path)
	}
	defer func() {
		if dropErr := held.Drop(); dropErr != nil && err == nil {
			env.Note(fmt.Sprintf("the %s event is recorded, but its lock is left; delete %s.lock.", ev.Kind, path))
		}
	}()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return fmt.Errorf(" in %s", path)
	}
	_, err = file.WriteString(ev.line(env.Clock.Now()))
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf(" in %s", path)
	}
	return nil
}

// RunAppend is events_append in lib/hopper/events.sh, for the commands that are still shell:
// KIND REPO REF TEXT TRAIN NOTIFY [MORE], where NOTIFY is true, false or empty, and MORE is a JSON
// object with further fields.
func RunAppend(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 6 && len(args) != 7 {
		return env.Fail(run.Usage, "events-append takes KIND REPO REF TEXT TRAIN NOTIFY [MORE].")
	}
	ev := Event{Kind: args[0], Repo: args[1], Ref: args[2], Text: args[3], Train: args[4]}
	if args[5] != "" {
		notify := args[5] == "true"
		ev.Notify = &notify
	}
	if len(args) == 7 {
		more, err := object(args[6])
		if err != nil {
			env.Note(fmt.Sprintf("the %s event is recorded without its further fields, which aren't one JSON object.", ev.Kind))
		}
		ev.More = more
	}
	Append(ctx, env, ev)
	return run.OK
}

// object returns the one JSON object that text is.
func object(text string) (*jsontext.Object, error) {
	values := jsontext.NewDecoder([]byte(text))
	value, err := values.Next()
	if err != nil {
		return nil, err
	}
	found, ok := value.(*jsontext.Object)
	if _, err := values.Next(); !ok || !errors.Is(err, io.EOF) {
		return nil, errors.New("not one JSON object")
	}
	return found, nil
}
