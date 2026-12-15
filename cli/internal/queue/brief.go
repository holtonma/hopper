package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

type author struct{ Login *string }

// view is an issue or a pull request, as gh prints it. Pointers are what can be missing or null.
type view struct {
	Title     string
	URL       string
	State     string
	Body      string
	Labels    []struct{ Name string }
	Author    author
	CreatedAt *string
	Comments  []struct {
		Author    author
		CreatedAt *string
		Body      string
	}
	// Only of a pull request.
	HeadRefName, BaseRefName   *string
	IsDraft, IsCrossRepository bool
	Files                      []struct {
		Path       string
		ChangeType *string
	}
}

// RunBrief is hopper brief: plain text to plan from, with the issue, where it stands in Hopper, and
// its comments.
func RunBrief(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	if len(args) != 1 {
		return env.Fail(run.Usage, "brief takes one issue or PR ref (see hopper brief --help)")
	}
	client := gh.New(env)
	ref, err := refs.Parse(args[0], func() (string, error) { return client.CurrentRepo(ctx) })
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	number := strconv.Itoa(ref.Number)
	pull := client.IsPull(ctx, ref.Repo, number)
	read := client.IssueView
	if pull {
		read = client.PullView
	}
	text, err := read(ctx, ref.Repo, number)
	if err != nil {
		return env.Fail(run.Error, cantRead(ref))
	}
	var v view
	err = json.Unmarshal([]byte(text), &v)
	if err == nil && v.Comments == nil { // gh gives an empty list when there are none
		err = errors.New("it has no comments list")
	}
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read %s: gh's answer isn't what hopper expects (%v). Try again, or update gh.", ref, err))
	}
	priority, standing, err := inHopper(ctx, env, client, ref)
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	return say(env, v.text(ref, pull, priority, standing))
}

// inHopper returns the priority and the status of an issue on the board. Without a project, or when
// it isn't on the board, it has none.
func inHopper(ctx context.Context, env run.Env, client *gh.Client, ref refs.Ref) (priority, standing string, err error) {
	priority, standing = "-", "not in Hopper"
	cfg, err := config.Load(env)
	if err != nil || !cfg.HasProject() {
		return priority, standing, err
	}
	b, err := load(ctx, env, client)
	if err != nil {
		return "", "", err
	}
	if item, ok := b.Find(ref); ok {
		priority, standing = or(item.Priority, "-"), status(item)
	}
	return priority, standing, nil
}

func (v view) text(ref refs.Ref, pull bool, priority, standing string) string {
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	say("%s: %s", ref, v.Title)
	if pull {
		more := ""
		if v.IsDraft {
			more += " (draft)"
		}
		if v.IsCrossRepository {
			more += " (from a fork)"
		}
		say("Pull request: %s -> %s%s", or(v.HeadRefName, "?"), or(v.BaseRefName, "?"), more)
	}
	say("URL: %s", v.URL)
	say("State: %s   Priority: %s   Status: %s", v.State, priority, standing)
	labels := []string{}
	for _, label := range v.Labels {
		labels = append(labels, label.Name)
	}
	if len(labels) == 0 {
		labels = []string{"-"}
	}
	say("Labels: %s", strings.Join(labels, ", "))
	say("Opened by %s on %s\n", or(v.Author.Login, "unknown"), or(v.CreatedAt, "?"))
	if v.Body == "" {
		v.Body = "(no description)"
	}
	say("%s\n", v.Body)
	if pull {
		say("--- Files (%d)", len(v.Files))
		for _, file := range v.Files {
			say("%s  %s", jsontext.Lower(or(file.ChangeType, "?")), file.Path)
		}
		say("")
	}
	say("--- Comments (%d)", len(v.Comments))
	for _, comment := range v.Comments {
		say("\n@%s, %s:\n%s", or(comment.Author.Login, "unknown"), or(comment.CreatedAt, "?"), comment.Body)
	}
	return b.String()
}
