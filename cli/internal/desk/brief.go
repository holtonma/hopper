package desk

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/candidates"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/run"
)

const shownNext = 5 // items listed under next, as in hopper map

// runBrief is hopper desk brief. What can't be read is named in it: a machine, the board, or the items'
// comments. The rest still shows.
func runBrief(ctx context.Context, args []string, env run.Env) int {
	asJSON := len(args) == 1 && args[0] == "--json"
	if len(args) > 0 && !asJSON {
		return env.Fail(run.Usage, "usage: hopper desk brief [--json]")
	}
	limit, err := seconds(env, waitName, waitDefault)
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	rexLimit, err := seconds(env, rexWaitName, rexWaitDefault)
	if err != nil {
		return env.Fail(run.Usage, err.Error())
	}
	cfg, err := config.Load(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	hosts, err := cfg.Machines()
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	at := env.Clock.Now().UTC().Format("2006-01-02T15:04:05Z")

	// A signal stops ssh, rex and rex-pair.
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	wait := askHosts(ctx, hosts, limit)
	local := localEntry(ctx, env, rexLimit)
	machines := append([]any{local}, wait()...)
	var enabled []string
	for _, m := range objects(machines) {
		for _, train := range objects(m.Get("trains")) {
			enabled = append(enabled, jsontext.Text(train.Get("repo")))
		}
	}
	var boardError, nextError any
	repos := []any{}
	if b, why := readBoard(ctx, env, cfg); why != "" {
		boardError = object("error", why)
	} else {
		if repos, why = b.repos(ctx, env, enabled); why != "" {
			nextError = "the order under Next may be wrong, as an item that a train sent back comes first: " + why
		}
		for _, m := range objects(machines) {
			if !jsontext.Given(m.Get("error")) {
				m.Set("lanes", b.current(objects(m.Get("lanes"))))
			}
		}
	}
	if stopped := lanes.Stopped(ctx); stopped != nil {
		return lanes.Exit(ctx, env, stopped)
	}
	brief := object("v", 1, "generated_at", at, "board", boardError, "machines", machines, "next_error", nextError, "repos", repos)
	if asJSON {
		return say(env, jsontext.Indent(brief)+"\n")
	}
	return say(env, briefText(brief))
}

// ---- the board

type deskBoard struct{ *board.Board }

// readBoard reads the board. Without it, why is the sentence for the user. What gh says is shown only when the
// board was read.
func readBoard(ctx context.Context, env run.Env, cfg *config.Config) (b *deskBoard, why string) {
	if !gh.Installed() {
		return nil, "gh is needed (https://cli.github.com)."
	}
	project, err := cfg.Project()
	if err != nil {
		return nil, err.Error()
	}
	var said strings.Builder
	quiet := env
	quiet.Stderr = &said
	loaded, err := board.Load(ctx, quiet, gh.New(quiet), project)
	if err != nil {
		return nil, err.Error()
	}
	if _, err := io.WriteString(env.Stderr, said.String()); err != nil {
		return nil, err.Error()
	}
	return &deskBoard{loaded}, ""
}

func statusName(item board.Item) string {
	if item.Status == nil {
		return "todo"
	}
	return jsontext.Lower(*item.Status)
}

// repos is the board's part for each repo that has an open item, or trains on some machine (enabled). why
// says what is wrong when the order of next can't be trusted.
func (b *deskBoard) repos(ctx context.Context, env run.Env, enabled []string) (all []any, why string) {
	names := map[string]string{} // as the board writes them, by their lower case
	add := func(repo string) {
		if _, ok := names[jsontext.Lower(repo)]; !ok {
			names[jsontext.Lower(repo)] = repo
		}
	}
	open := map[string][]board.Item{}
	for _, item := range b.Items {
		if !item.Archived && !item.Done() {
			add(item.Repo)
			open[jsontext.Lower(item.Repo)] = append(open[jsontext.Lower(item.Repo)], item)
		}
	}
	for _, repo := range enabled {
		add(repo)
	}
	keys := slices.Sorted(maps.Keys(names))
	// The comments say which items a train sent back, and lanes take those first. All repos at once.
	var ids []string
	for _, key := range keys {
		for _, item := range candidates.Todo(b.Board, key) {
			if item.ContentID != "" {
				ids = append(ids, item.ContentID)
			}
		}
	}
	about, why := comments(ctx, env, ids)
	all = []any{}
	for _, key := range keys {
		next, needs, waiting := []any{}, []any{}, []any{}
		order := candidates.Order(key, candidates.Todo(b.Board, key), about)
		for _, item := range order[:min(shownNext, len(order))] {
			next = append(next, object("ref", item.Ref, "title", item.Title, "why", item.Why, "url", item.URL))
		}
		inReview := 0
		for _, item := range open[key] {
			switch statusName(item) {
			case "needs you":
				needs = append(needs, object("ref", item.Ref, "title", item.Title, "url", item.URL))
			case "waiting":
				blockers := []any{}
				for _, ref := range item.WaitingFor() {
					blockers = append(blockers, ref)
				}
				waiting = append(waiting, object("ref", item.Ref, "title", item.Title, "for", blockers, "url", item.URL))
			case "in review":
				inReview++
			}
		}
		all = append(all, object("repo", names[key], "next", next, "needs_you", needs, "waiting", waiting, "in_review", inReview))
	}
	return all, why
}

// comments reads the comments of items by content ID. why says what is wrong when some aren't there: lane
// next passes over an item that GitHub leaves out of its answer, and here that is said as well.
func comments(ctx context.Context, env run.Env, ids []string) (about map[string]gh.LaneItem, why string) {
	env.Stderr = io.Discard
	about, err := gh.New(env).LaneComments(ctx, ids)
	switch {
	case errors.Is(err, gh.ErrUnreachable):
		return nil, "can't reach GitHub to read the comments of the board's candidates; try again in a few minutes."
	case errors.Is(err, gh.ErrNoNodes):
		return nil, "GitHub's answer about the comments of the board's candidates isn't what hopper expects; try again, and report it if it stays."
	case err != nil:
		return nil, "can't read the comments of the board's candidates; check gh auth status and try again."
	}
	if slices.ContainsFunc(ids, func(id string) bool { _, ok := about[id]; return !ok }) {
		why = "GitHub's answer leaves out some items' comments; try again in a few minutes."
	}
	return about, why
}

// current are the lanes as the board has them: a record can outlive its claim, so only the board says what a
// lane still has. A lane pane whose record is stale is still a lane.
func (b *deskBoard) current(all []*jsontext.Object) []any {
	doing := map[string]bool{}
	for _, item := range b.Items {
		if !item.Archived && statusName(item) == "in progress" {
			doing[jsontext.Lower(item.Ref)] = true
		}
	}
	kept, busy := []any{}, map[any]bool{}
	var stale []*jsontext.Object
	for _, lane := range all {
		if ref, ok := lane.Get("ref").(string); ok && !doing[jsontext.Lower(ref)] {
			stale = append(stale, lane)
			continue
		}
		kept = append(kept, lane)
		busy[lane.Get("block")] = true
	}
	block := func(lane *jsontext.Object) string { text, _ := lane.Get("block").(string); return text }
	slices.SortStableFunc(stale, func(a, b *jsontext.Object) int { return cmp.Compare(block(a), block(b)) })
	for _, lane := range stale {
		if lane.Get("registered") != true || busy[lane.Get("block")] {
			continue
		}
		busy[lane.Get("block")] = true
		lane.Set("ref", nil)
		lane.Set("claimed_at", nil)
		lane.Delete("review_limit")
		if lane.Has("review") {
			lane.Set("review", nil)
		}
		kept = append(kept, lane)
	}
	return kept
}
