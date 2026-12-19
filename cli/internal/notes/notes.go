// Package notes keeps the short notes that a session leaves for the next one, in a notes.json: those of the
// desk (hopper desk note) and of a repo's conductor (hopper train note).
package notes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	longest   = 500              // characters in a note
	last      = 999999999        // the highest number of a note, as --done takes 9 digits
	lockLimit = 10 * time.Second // how long a writer waits for another
)

// Store is a folder with a notes.json: {next, notes: [{n, at, text}]}. A number is never used again, so
// dropping one late can't drop another note.
type Store struct {
	Dir     string
	What    string // in messages: "desk note"
	Command string // "hopper desk note"
	List    string // how to see the notes: "hopper desk brief lists them"
}

// File is where the notes are.
func (s Store) File() string { return s.Dir + "/notes.json" }

// damaged is the sentence for notes that can't be used.
func (s Store) damaged() error {
	return lanes.Fail(run.Error, "the notes in "+s.File()+" are damaged; fix the file or move it away.")
}

// Read returns the notes, in their order: {n, at, text} and whatever else they have. An error is a Failure:
// the file is damaged. It is too when two notes have the same number, or the next one is already in use.
func (s Store) Read() ([]*jsontext.Object, error) {
	_, notes, err := s.read()
	return notes, err
}

func (s Store) read() (all *jsontext.Object, notes []*jsontext.Object, err error) {
	text, err := os.ReadFile(s.File())
	if errors.Is(err, fs.ErrNotExist) {
		all = &jsontext.Object{}
		all.Set("next", 1)
		all.Set("notes", []any{})
		return all, nil, nil
	}
	if err != nil {
		return nil, nil, s.damaged()
	}
	values := jsontext.NewDecoder(text)
	v, err := values.Next()
	if err != nil {
		return nil, nil, s.damaged()
	}
	if _, err := values.Next(); !errors.Is(err, io.EOF) {
		return nil, nil, s.damaged()
	}
	all, ok := v.(*jsontext.Object)
	if !ok {
		return nil, nil, s.damaged()
	}
	next := number(all.Get("next"))
	list, ok := all.Get("notes").([]any)
	if !ok || next < 1 || next > last+1 {
		return nil, nil, s.damaged()
	}
	used := map[int]bool{}
	for _, v := range list {
		note, ok := v.(*jsontext.Object)
		if !ok {
			return nil, nil, s.damaged()
		}
		n := number(note.Get("n"))
		_, dated := note.Get("at").(string)
		_, said := note.Get("text").(string)
		if !dated || !said || n < 1 || n >= next || used[n] {
			return nil, nil, s.damaged()
		}
		used[n] = true
		notes = append(notes, note)
	}
	return all, notes, nil
}

// number returns a whole JSON number from 1 up, or 0 for anything else. The largest that counts is last+1.
func number(v any) int {
	switch v := v.(type) {
	case int:
		return v
	case json.Number:
		if n, err := v.Float64(); err == nil && n == math.Trunc(n) && n >= 1 && n <= last+1 {
			return int(n)
		}
	}
	return 0
}

var (
	control  = regexp.MustCompile(`\p{Cc}+`)
	noteName = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
)

// change is what the arguments ask for.
type change struct {
	done int    // the note to drop, or 0
	text string // the note to add
}

func (s Store) parse(args []string) (c change, err error) {
	usage := func(format string, values ...any) (change, error) {
		return change{}, lanes.Fail(run.Usage, fmt.Sprintf(format, values...))
	}
	have := false
	for len(args) > 0 {
		switch arg := args[0]; {
		case arg == "--done":
			if len(args) < 2 {
				return usage("--done needs the number of a note.")
			}
			if !noteName.MatchString(args[1]) {
				return usage("--done takes the number of a note: %s", args[1])
			}
			if c.done, err = strconv.Atoi(args[1]); err != nil {
				return usage("--done takes the number of a note: %s", args[1])
			}
			args = args[2:]
		case arg == "--":
			if len(args) != 2 || have {
				return usage("%s takes one text; put it in quotes.", s.What)
			}
			c.text, have, args = args[1], true, nil
		case strings.HasPrefix(arg, "-"):
			return usage("unknown option for %s: %s (put -- before a text that starts with -)", s.What, arg)
		case have:
			return usage("%s takes one text; put it in quotes.", s.What)
		default:
			c.text, have, args = arg, true, args[1:]
		}
	}
	if c.done > 0 {
		if have {
			return usage("--done goes without a text.")
		}
		return c, nil
	}
	if !have {
		return usage("usage: %s \"TEXT\" | --done N", s.Command)
	}
	c.text = strings.Trim(control.ReplaceAllString(string(jsontext.Clean([]byte(c.text))), " "), " ")
	if c.text == "" {
		return usage("the note is empty.")
	}
	if utf8.RuneCountInString(c.text) > longest {
		return usage("a note has at most %d characters; make it shorter.", longest)
	}
	return c, nil
}

// Edit adds a note (one text) or drops one (--done N), and returns the exit code.
func (s Store) Edit(ctx context.Context, args []string, env run.Env) int {
	c, err := s.parse(args)
	if err != nil {
		return lanes.Exit(ctx, env, err)
	}
	// A signal lets go of the lock.
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	said, err := s.change(ctx, env, c)
	if err != nil {
		return lanes.Exit(ctx, env, err)
	}
	if _, err := fmt.Fprintln(env.Stdout, said); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

func (s Store) change(ctx context.Context, env run.Env, c change) (said string, err error) {
	if err := os.MkdirAll(s.Dir, 0o777); err != nil {
		return "", lanes.Fail(run.Error, "can't create "+s.Dir)
	}
	held, err := lock.Take(ctx, env.Clock, s.Dir+"/.lock", lockLimit)
	if err != nil {
		return "", lanes.Fail(run.Error, "couldn't lock the notes in "+s.Dir+"; try again.")
	}
	defer func() {
		if dropErr := held.Drop(); dropErr != nil && err == nil {
			env.Note("the notes are saved, but their lock is left; delete " + s.Dir + "/.lock.")
		}
	}()
	all, notes, err := s.read()
	if err != nil {
		return "", err
	}
	kept := []any{}
	for _, note := range notes {
		if number(note.Get("n")) != c.done {
			kept = append(kept, note)
		}
	}
	if c.done > 0 {
		if len(kept) == len(notes) {
			return "", lanes.Fail(run.Nothing, fmt.Sprintf("there is no open note %d; %s.", c.done, s.List))
		}
		said = fmt.Sprintf("dropped note %d", c.done)
	} else {
		n := number(all.Get("next"))
		if n > last {
			return "", lanes.Fail(run.Error, "the notes in "+s.File()+" have used every number; move the file away to start again.")
		}
		var note jsontext.Object
		note.Set("n", n)
		note.Set("at", env.Clock.Now().UTC().Format("2006-01-02T15:04:05Z"))
		note.Set("text", c.text)
		kept = append(kept, &note)
		all.Set("next", n+1)
		said = fmt.Sprintf("note %d: %s", n, c.text)
	}
	all.Set("notes", kept)
	if err := files.Publish(s.File(), jsontext.Compact(all)+"\n"); err != nil {
		return "", lanes.Fail(run.Error, "can't write "+s.File())
	}
	return said, nil
}
