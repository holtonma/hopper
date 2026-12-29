// Package keptboard is the board that hopper map keeps in hopper's state folder, in map/board.json, so that
// GitHub is asked for the board at most once in a while, and so that hopper board can show it at once.
// board.json holds {owner, project, tried_at, read_at, error, board}. The folder is made 0700 and the file
// written 0600, as files.PublishPrivate does: only its owner can read it. It is never in the trains folder.
package keptboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/mapserver"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// Shown is what a snapshot says about the board it used: when it was read from GitHub, and why the last
// try failed (a string), or nil.
type Shown struct {
	ReadAt time.Time
	Error  any
}

// File is where the board is kept.
func File(env run.Env) (string, error) {
	dir, err := mapserver.Dir(env)
	if err != nil {
		return "", err
	}
	return dir + "/board.json", nil
}

// Load returns the kept board when its last try is at most maxAge seconds old, or else reads it from GitHub
// and keeps it. A failed read counts as a try and keeps the last good board, so a GitHub that fails isn't
// asked more often. An error is the sentence for the user.
func Load(ctx context.Context, env run.Env, project config.Project, maxAge int64) (*board.Board, Shown, error) {
	file, err := File(env)
	if err != nil {
		return nil, Shown{}, err
	}
	now := env.Clock.Now().Unix()
	saved := savedBoard(file, project)
	if tried, ok := number(saved, "tried_at"); !ok || now-tried < 0 || now-tried > maxAge {
		var said bytes.Buffer
		quiet := env
		quiet.Stderr = &said
		fresh, err := board.Load(ctx, quiet, gh.New(quiet), project)
		var kept, readAt, why any
		if err == nil {
			// Its notes; what gh said about a failure isn't shown, as the error says it.
			_, _ = env.Stderr.Write(said.Bytes())
			if kept, err = boardValue(fresh); err != nil {
				return nil, Shown{}, errors.New("couldn't put the board together. Check: hopper doctor")
			}
			readAt = now
		} else {
			why = strings.TrimPrefix(err.Error(), "hopper: ")
			if why == "" {
				why = "can't read the board. Check: hopper doctor"
			}
			if saved != nil {
				kept, readAt = saved.Get("board"), saved.Get("read_at")
			}
		}
		saved = &jsontext.Object{}
		saved.Set("owner", project.Owner)
		saved.Set("project", project.Number)
		saved.Set("tried_at", now)
		saved.Set("read_at", readAt)
		saved.Set("error", why)
		saved.Set("board", kept)
		if os.MkdirAll(files.Parent(file), 0o700) != nil || publishPrivate(file, jsontext.Compact(saved)+"\n") != nil {
			env.Note("couldn't save the board in " + file + ", so every snapshot reads it from GitHub.")
		}
	}
	return decode(file, saved)
}

// Kept returns the kept board whatever its age, and never asks GitHub. An error is the sentence for the
// user: there is none, or it is of another project, or damaged.
func Kept(env run.Env, project config.Project) (*board.Board, Shown, error) {
	file, err := File(env)
	if err != nil {
		return nil, Shown{}, err
	}
	saved := savedBoard(file, project)
	if saved == nil {
		return nil, Shown{}, errors.New("no board is kept yet; hopper map --json reads one")
	}
	return decode(file, saved)
}

func decode(file string, saved *jsontext.Object) (*board.Board, Shown, error) {
	if saved.Get("board") == nil {
		message, _ := saved.Get("error").(string)
		return nil, Shown{}, errors.New(message)
	}
	var b board.Board
	if err := json.Unmarshal([]byte(jsontext.Compact(saved.Get("board"))), &b); err != nil {
		return nil, Shown{}, errors.New("can't read the board kept in " + file + "; remove it, and run this again.")
	}
	readAt, _ := number(saved, "read_at")
	return &b, Shown{ReadAt: time.Unix(readAt, 0).UTC(), Error: saved.Get("error")}, nil
}

// savedBoard returns what board.json says about this project, or nil when it is missing, damaged, or of
// another project.
func savedBoard(file string, project config.Project) *jsontext.Object {
	saved := trainstate.ReadObject(file)
	if saved == nil || saved.Get("owner") != project.Owner || saved.Get("project") != project.Number {
		return nil
	}
	if _, ok := number(saved, "tried_at"); !ok {
		return nil
	}
	_, why := saved.Get("error").(string)
	_, read := number(saved, "read_at")
	b, _ := saved.Get("board").(*jsontext.Object)
	if saved.Get("board") == nil && why {
		return saved
	}
	if b == nil {
		return nil
	}
	if _, ok := b.Get("items").([]any); ok && read {
		return saved
	}
	return nil
}

// number returns a whole number of an object; ok is false when it isn't one, or there is no object.
func number(o *jsontext.Object, key string) (int64, bool) {
	if o == nil {
		return 0, false
	}
	switch v := o.Get(key).(type) {
	case int64:
		return v, true
	case int:
		return int64(v), true
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n, true
		}
		if f, err := v.Float64(); err == nil {
			return int64(f), true
		}
	}
	return 0, false
}

// boardValue is a board as the JSON that the shell kept in board.json.
func boardValue(b *board.Board) (any, error) {
	var text bytes.Buffer
	out := json.NewEncoder(&text)
	out.SetEscapeHTML(false)
	if err := out.Encode(b); err != nil {
		return nil, err
	}
	return jsontext.NewDecoder(text.Bytes()).Next()
}

// publishPrivate is files.PublishPrivate; the tests make it fail.
var publishPrivate = files.PublishPrivate
