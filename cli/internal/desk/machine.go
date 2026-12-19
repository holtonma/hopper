package desk

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

const recentTrains = 3 // trains listed under recent

// machine is the state of this machine, from its own files, rex and rex-pair: never from GitHub. It is an
// error when a part of it can't be read, as a list that is empty then would say that nothing is registered.
// limit is for each question to rex or rex-pair.
func machine(ctx context.Context, env run.Env, limit time.Duration) (*jsontext.Object, error) {
	state, err := env.StateDir()
	if err != nil {
		return nil, err
	}
	doc := object("v", 1)
	// Before everything else: an event from now on is read again later, not lost.
	doc.Set("cursor", cursorJSON(ctx, env, state+"/desk"))
	listNotes(doc, state+"/desk")

	var trains []*train
	for _, repo := range trainstate.Enabled(state + "/trains") {
		trains = append(trains, readTrain(ctx, env, state+"/trains", repo))
	}
	known, err := registeredPanes(env)
	if err != nil {
		return nil, err
	}
	claims, err := lanes.NewRecords(env).All()
	if err != nil {
		return nil, err
	}
	var blocks []string
	for _, claim := range claims {
		if claim.Block != nil {
			blocks = append(blocks, *claim.Block)
		}
	}
	for _, pane := range known {
		if pane.role == "lane" || pane.role == "conductor" {
			blocks = append(blocks, pane.block)
		}
	}
	r := &reader{registered: known, states: panes.States(ctx, blocks, limit), reviews: readReviews(ctx, limit)}

	all, conductors := []any{}, []any{}
	for _, t := range trains {
		all = append(all, t.json)
		conductor, err := r.conductor(state+"/trains/"+t.repo, t)
		if err != nil {
			return nil, err
		}
		conductors = append(conductors, conductor)
	}
	doc.Set("trains", all)
	doc.Set("lanes", r.lanes(claims))
	doc.Set("conductors", conductors)
	return doc, nil
}

// listNotes adds the open notes to doc, or why they can't be read.
func listNotes(doc *jsontext.Object, dir string) {
	found, err := store(dir).Read()
	list := []any{}
	for _, note := range found {
		list = append(list, object("n", note.Get("n"), "at", note.Get("at"), "text", note.Get("text")))
	}
	doc.Set("notes", list)
	if err != nil {
		doc.Set("notes_error", err.Error())
	}
}

// ---- trains

// train is an enabled repo.
type train struct {
	repo string
	json *jsontext.Object // its status, and its last trains that aren't open, newest first; or {repo, error}
	open *jsontext.Object // its open train, or an empty object
}

func readTrain(ctx context.Context, env run.Env, dir, repo string) *train {
	status, err := trainstate.Status(ctx, env, dir, repo)
	if err != nil {
		return &train{repo, object("repo", repo, "error", "its train state on this machine can't be read."), &jsontext.Object{}}
	}
	recent := []any{}
	for _, saved := range trainstate.Read(dir + "/" + repo) {
		if ended := endedTrain(saved); ended != nil {
			recent = append([]any{ended}, recent...)
		}
	}
	status.Set("recent", recent[:min(recentTrains, len(recent))])
	return &train{repo, status, jsontext.Child(status, "open_train")}
}

// endedTrain is a train that isn't open any more. It is nil for an open one, and for one whose state is damaged.
func endedTrain(saved trainstate.Saved) *jsontext.Object {
	if saved.State == nil || saved.Open() {
		return nil
	}
	cars, carsOK := numbers(saved.State.Get("cars"))
	config, configOK := member(saved.State, "settings")
	if !carsOK || !configOK {
		return nil
	}
	deploy, deployOK := member(config, "deploy")
	notify, notifyOK := member(config, "notify")
	if !deployOK || !notifyOK {
		return nil
	}
	return object("id", saved.ID, "status", saved.State.Get("status"),
		"when", or(saved.State.Get("shipped_at"), saved.State.Get("merged_at"), saved.State.Get("updated")),
		"cars", cars, "merge_only", deploy.Get("none") == true, "notify", notify.Get("push") != false)
}

// member returns the object at a key, or an empty one when there is none. ok is false for anything else.
func member(o *jsontext.Object, key string) (found *jsontext.Object, ok bool) {
	if o.Get(key) == nil {
		return &jsontext.Object{}, true
	}
	found, ok = o.Get(key).(*jsontext.Object)
	return found, ok
}

// numbers are the pull request numbers of a train's cars.
func numbers(cars any) (found []any, ok bool) {
	found = []any{}
	if !jsontext.Given(cars) {
		return found, true
	}
	list, ok := cars.([]any)
	for _, v := range list {
		car, isCar := v.(*jsontext.Object)
		if !isCar {
			return nil, false
		}
		found = append(found, car.Get("number"))
	}
	return found, ok
}

// ---- panes

// registered is a pane that a session registered with hopper wake.
type registered struct {
	block       string
	role        any
	repo        any // as its session wrote it, or nil
	since       string
	pausedUntil any
	refresh     bool
}

func registeredPanes(env run.Env) ([]registered, error) {
	all, err := panes.Registered(env)
	if err != nil {
		return nil, err
	}
	var found []registered
	for _, one := range all {
		pane, ok := one.JSON.(*jsontext.Object)
		if !ok {
			continue
		}
		block, named := pane.Get("block").(string)
		paused, readable := member(pane, "paused")
		if !named || !readable {
			continue
		}
		r := registered{block: block, role: pane.Get("role"), refresh: pane.Get("refresh") == true}
		if repo, ok := pane.Get("repo").(string); ok {
			r.repo = repo
		}
		r.since, _ = pane.Get("registered").(string)
		if until, ok := paused.Get("reset_local").(string); ok && paused.Get("sent") != true {
			r.pausedUntil = until
		}
		found = append(found, r)
	}
	return found, nil
}

// reader puts the lanes and the conductors together.
type reader struct {
	registered []registered
	states     *jsontext.Object // what each pane is doing, or nil without rex
	reviews    *reviews         // or nil without rex-pair
}

// pane adds what a pane is doing to an entry: null when the entry has no pane, nothing without rex.
func (r *reader) pane(entry *jsontext.Object, block any) {
	if r.states == nil {
		return
	}
	name, ok := block.(string)
	if !ok {
		entry.Set("pane", nil)
		return
	}
	pane := object("block", name, "state", r.states.Get(name), "paused_until", nil)
	if at := slices.IndexFunc(r.registered, func(p registered) bool { return p.block == name }); at >= 0 {
		pane.Set("paused_until", r.registered[at].pausedUntil)
		if r.registered[at].refresh {
			pane.Set("refresh", true)
		}
	}
	entry.Set("pane", pane)
}

// lanes are the claims, and the lane panes that have none.
func (r *reader) lanes(claims []lanes.Record) []any {
	isLane := map[string]bool{}
	for _, pane := range r.registered {
		if pane.role == "lane" {
			isLane[pane.block] = true
		}
	}
	all, claimed := []any{}, map[string]bool{}
	for _, claim := range claims {
		entry := object("repo", claim.Repo, "lane", orNull(claim.Lane), "ref", claim.Ref, "claimed_at", claim.ClaimedAt,
			"block", orNull(claim.Block), "registered", false)
		if claim.Block != nil {
			claimed[*claim.Block] = true
			entry.Set("registered", isLane[*claim.Block])
		}
		r.pane(entry, entry.Get("block"))
		r.reviews.add(entry, claim.Repo, func(id string) bool { return ofItem(id, claim.Ref) })
		all = append(all, entry)
	}
	for _, pane := range r.registered {
		if pane.role != "lane" || claimed[pane.block] {
			continue
		}
		entry := object("repo", pane.repo, "lane", nil, "ref", nil, "claimed_at", nil, "block", pane.block, "registered", true)
		r.pane(entry, pane.block)
		if r.reviews != nil {
			entry.Set("review", nil)
		}
		all = append(all, entry)
	}
	return all
}

// conductor is who runs a repo's trains: of several panes the newest one that isn't gone. dir is the
// repo's folder.
func (r *reader) conductor(dir string, t *train) (*jsontext.Object, error) {
	var found []registered
	for _, pane := range r.registered {
		if repo, _ := pane.repo.(string); pane.role == "conductor" && jsontext.Lower(repo) == t.repo {
			found = append(found, pane)
		}
	}
	here := func(p registered) int {
		if r.states == nil || r.states.Get(p.block) != "gone" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(found, func(a, b registered) int {
		return cmp.Or(cmp.Compare(here(a), here(b)), cmp.Compare(a.since, b.since))
	})
	var block any
	if len(found) > 0 {
		block = found[len(found)-1].block
	}
	entry := object("repo", t.repo, "registered", block != nil, "train", or(t.open.Get("id"), nil), "phase", or(t.open.Get("phase"), nil))
	r.pane(entry, block)
	if r.reviews == nil {
		return entry, nil
	}
	entry.Set("review", nil)
	if id := t.open.Get("id"); jsontext.Given(id) {
		file := dir + "/runs/" + jsontext.Text(id) + "/state.json"
		state := trainstate.ReadObject(file)
		if state == nil {
			return nil, fmt.Errorf("can't read the state of the open train in %s", file)
		}
		if review := state.Get("review_id"); jsontext.Given(review) {
			r.reviews.add(entry, t.repo, func(run string) bool { return run == jsontext.Text(review) })
		}
	}
	return entry, nil
}
