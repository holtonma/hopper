// Package queue has the commands that read the board and the issues on it (hopper list, next, queue,
// brief, name and where) and those that change them: add, set, move, claim, status, done, shipped, hold
// and queue add, rm and clear.
//
// A command that changes something checks every argument before its first write, and takes the lock
// that its decision needs (internal/lanes) before it reads the board. A failed write ends it before
// the event of that change.
package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

const noGH = "gh is needed (https://cli.github.com)."

// RunList is hopper list: the backlog, by priority and then as on the board.
func RunList(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	f, err := parse("list", args, "--label", "--repo", "--status", "--limit", "--all", "--done", "--json")
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	client := gh.New(env)
	if err := f.scope(ctx, env, client); err != nil {
		return env.Fail(run.Usage, err.Error()+".")
	}
	b, err := load(ctx, env, client)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return show(env, f.of(b, board.ByPriority), f.json, false)
}

// RunNext is hopper next: the first Todo item of the queue, or else of the backlog.
func RunNext(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	f, err := parse("next", args, "--label", "--repo", "--all", "--json")
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	client := gh.New(env)
	if err := f.scope(ctx, env, client); err != nil {
		return env.Fail(run.Usage, err.Error()+".")
	}
	b, err := load(ctx, env, client)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	f.status = "Todo"
	found := f.of(b, board.ByQueue)
	if len(found) == 0 {
		found = f.of(b, board.ByPriority)
	}
	if len(found) == 0 {
		if f.scoped {
			return env.Fail(run.Nothing, "nothing to do in "+f.repo+": no Todo items match. hopper next --all looks at the whole board.")
		}
		return env.Fail(run.Nothing, "nothing to do: no Todo items match.")
	}
	if f.json {
		return say(env, jsontext.Indent(public(found[0]))+"\n")
	}
	return show(env, found[:1], false, false)
}

// showQueue is hopper queue without a subcommand. It is about the whole board.
func showQueue(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	f, err := parse("queue", args, "--json")
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	b, err := load(ctx, env, gh.New(env))
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return show(env, f.of(b, board.ByQueue), f.json, true)
}

// RunName is hopper name: a short name for a session about an issue.
func RunName(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	if len(args) != 1 {
		return env.Fail(run.Usage, "name takes one issue ref (see hopper name --help)")
	}
	client := gh.New(env)
	ref, err := refs.Parse(args[0], func() (string, error) { return client.CurrentRepo(ctx) })
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	title, err := client.IssueTitle(ctx, ref.Repo, strconv.Itoa(ref.Number))
	if err != nil {
		return env.Fail(run.Error, cantRead(ref))
	}
	return say(env, checkout.Name(ref, title)+"\n")
}

// RunWhere is hopper where: the local checkout of a repo, or of an issue's repo. It needs gh only to
// tell which repo we are in.
func RunWhere(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 {
		return env.Fail(run.Usage, "where takes one issue ref or owner/repo (see hopper where --help)")
	}
	repo := args[0]
	if strings.Contains(repo, "#") || digits.MatchString(repo) {
		ref, err := refs.Parse(repo, func() (string, error) { return gh.New(env).CurrentRepo(ctx) })
		if err != nil {
			return env.Fail(run.Usage, err.Error())
		}
		repo = ref.Repo
	} else if !refs.ValidRepo(repo) {
		return env.Fail(run.Usage, "not a repo: "+repo+" (use owner/repo or an issue ref)")
	}
	cfg, err := config.Load(env)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	dir, err := checkout.Find(ctx, env, cfg, repo)
	if errors.Is(err, checkout.ErrNone) {
		return env.Fail(run.Nothing, err.Error()+".")
	} else if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, dir+"\n")
}

func cantRead(ref refs.Ref) string {
	return "can't read " + ref.String() + ". Check the ref and gh auth status."
}

// load reads the board that the config names. An error is the sentence for the user.
func load(ctx context.Context, env run.Env, client *gh.Client) (*board.Board, error) {
	cfg, err := config.Load(env)
	if err != nil {
		return nil, err
	}
	project, err := cfg.Project()
	if err != nil {
		return nil, err
	}
	return board.Load(ctx, env, client, project)
}

// say prints an answer, which has its own line ends.
func say(env run.Env, text string) int {
	if _, err := io.WriteString(env.Stdout, text); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't print the answer: %v.", err))
	}
	return run.OK
}

// show prints items as JSON or one on each line, with their place in the queue when queued.
func show(env run.Env, items []board.Item, asJSON, queued bool) int {
	if asJSON {
		return say(env, jsonList(items))
	}
	var text strings.Builder
	for _, item := range items {
		if queued {
			text.WriteString(strconv.FormatFloat(math.Floor(*item.Queue), 'f', -1, 64) + ". ")
		}
		text.WriteString(line(item) + "\n")
	}
	return say(env, text.String())
}

// jsonList is items as the JSON that --json prints, with its line end.
func jsonList(items []board.Item) string {
	list := []any{}
	for _, item := range items {
		list = append(list, public(item))
	}
	return jsontext.Indent(list) + "\n"
}

// line is an item as text: P1  owner/repo#12  Title  [a, b]  (Todo)
func line(item board.Item) string {
	kind, labels := "", ""
	if item.Kind == "pr" {
		kind = "PR "
	}
	if len(item.Labels) > 0 {
		labels = "  [" + strings.Join(item.Labels, ", ") + "]"
	}
	return or(item.Priority, "-") + "  " + kind + item.Ref + "  " + item.Title + labels + "  (" + status(item) + ")"
}

// status is an item's status as text, with what it waits for. Refs in its own repo are short.
func status(item board.Item) string {
	if item.Status == nil || *item.Status != "Waiting" {
		return or(item.Status, "Todo")
	}
	var waits []string
	for _, ref := range item.WaitingFor() {
		if repo, number, _ := strings.Cut(ref, "#"); jsontext.Lower(repo) == jsontext.Lower(item.Repo) {
			ref = "#" + number
		}
		waits = append(waits, ref)
	}
	return "Waiting for " + strings.Join(waits, ", ")
}

// public is an item as --json prints it.
func public(item board.Item) *jsontext.Object {
	var o jsontext.Object
	o.Set("ref", item.Ref)
	o.Set("kind", item.Kind)
	o.Set("repo", item.Repo)
	o.Set("number", item.Number)
	o.Set("title", item.Title)
	o.Set("url", item.URL)
	o.Set("state", item.State)
	o.Set("labels", list(item.Labels))
	o.Set("priority", value(item.Priority))
	o.Set("status", value(item.Status))
	if item.Queue == nil {
		o.Set("queue", nil)
	} else {
		o.Set("queue", json.Number(item.QueueText))
	}
	o.Set("position", item.Position)
	o.Set("waiting_for", list(item.WaitingFor()))
	return &o
}

func list(texts []string) []any {
	out := []any{}
	for _, text := range texts {
		out = append(out, text)
	}
	return out
}

func value(text *string) any {
	if text == nil {
		return nil
	}
	return *text
}

// or is text, or other when there is none. An empty text is one.
func or(text *string, other string) string {
	if text == nil {
		return other
	}
	return *text
}
