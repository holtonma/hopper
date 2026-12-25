package livemap

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/candidates"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/mapserver"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// nextMax is how many items hopper.next lists.
const nextMax = 5

// failure is the sentence for the user, and the exit code.
type failure struct {
	code    int
	message string
}

func (f failure) Error() string { return f.message }

func fail(message string) error { return failure{run.Error, message} }

// snapshot is hopper map --json: one board read (or the kept one, with maxAge), the local train state and
// the lane records, of every repo or of one. The format is in docs/map.md.
func snapshot(ctx context.Context, env run.Env, only string, maxAge int64, kept bool) error {
	cfg, err := config.Load(env)
	if err != nil {
		return fail(err.Error())
	}
	project, err := cfg.Project()
	if err != nil {
		return fail(err.Error())
	}
	var b *board.Board
	var shown any // {read_at, error} of a kept board
	if kept {
		if b, shown, err = keptBoard(ctx, env, project, maxAge); err != nil {
			return err
		}
	} else if b, err = board.Load(ctx, env, gh.New(env), project); err != nil {
		return fail(err.Error())
	}
	state, err := env.StateDir()
	if err != nil {
		return fail(err.Error())
	}
	trains := state + "/trains"
	repos := mapRepos(b, trainstate.Enabled(trains), only)
	// Before the train state is read: what an event of an earlier second says is in the snapshot.
	at := env.Clock.Now().UTC().Format(time.RFC3339)
	records, err := lanes.NewRecords(env).All()
	if err != nil {
		return fail(err.Error())
	}
	all := []any{}
	for _, repo := range repos {
		one, err := repoJSON(ctx, env, b, trains, repo, records)
		if err != nil {
			return err
		}
		all = append(all, one)
	}
	var o jsontext.Object
	o.Set("v", 2)
	o.Set("generated_at", at)
	if shown != nil {
		o.Set("board", shown)
	}
	o.Set("repos", all)
	_, err = fmt.Fprintln(env.Stdout, jsontext.Indent(&o))
	return err
}

// mapRepos returns the repos to show: those with an item on the board and the enabled ones, or only ONLY.
// GitHub ignores case in names; the board's casing wins. In the order of their names in lower case.
func mapRepos(b *board.Board, enabled []string, only string) []string {
	var onBoard []string
	for _, item := range b.Items {
		if !item.Archived {
			onBoard = append(onBoard, item.Repo)
		}
	}
	names := map[string]string{}
	add := func(repo string) {
		if key := jsontext.Lower(repo); names[key] == "" {
			names[key] = repo
		}
	}
	if only == "" {
		for _, repo := range slices.Concat(onBoard, enabled) {
			add(repo)
		}
	} else {
		add(only)
	}
	var keys []string
	for key := range names {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var repos []string
	for _, key := range keys {
		name := names[key]
		for _, repo := range onBoard {
			if jsontext.Lower(repo) == key {
				name = repo
				break
			}
		}
		repos = append(repos, name)
	}
	return repos
}

// ---- The board, kept for a while ---------------------------------------------------------
// The server asks for a snapshot after events and once a minute, and each board read costs API budget that
// the lanes and conductors share. board.json holds {owner, project, tried_at, read_at, error, board}.
// GitHub is asked again only when the last try is more than maxAge seconds old. A failed read counts as a
// try and keeps the last good board, so a GitHub that fails isn't asked more often.

// keptBoard returns the board from board.json when its last try is at most maxAge seconds old, or else
// from GitHub, and {read_at, error} of it.
func keptBoard(ctx context.Context, env run.Env, project config.Project, maxAge int64) (*board.Board, any, error) {
	dir, err := mapserver.Dir(env)
	if err != nil {
		return nil, nil, fail(err.Error())
	}
	file := dir + "/board.json"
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
				return nil, nil, fail("couldn't put the board together. Check: hopper doctor")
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
		if os.MkdirAll(dir, 0o700) != nil || publishPrivate(file, jsontext.Compact(saved)+"\n") != nil {
			env.Note("couldn't save the board in " + file + ", so every snapshot reads it from GitHub.")
		}
	}
	if saved.Get("board") == nil {
		message, _ := saved.Get("error").(string)
		return nil, nil, fail(message)
	}
	var b board.Board
	if err := json.Unmarshal([]byte(jsontext.Compact(saved.Get("board"))), &b); err != nil {
		return nil, nil, fail("can't read the board kept in " + file + "; remove it, and run this again.")
	}
	readAt, _ := number(saved, "read_at")
	var shown jsontext.Object
	shown.Set("read_at", time.Unix(readAt, 0).UTC().Format(time.RFC3339))
	shown.Set("error", saved.Get("error"))
	return &b, &shown, nil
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

// ---- One repo --------------------------------------------------------------------------

var trainID = regexp.MustCompile(`^[0-9]{8}-[0-9]+$`)

// repoJSON is one repo of the map.
func repoJSON(ctx context.Context, env run.Env, b *board.Board, trains, repo string, records []lanes.Record) (any, error) {
	r := jsontext.Lower(repo)
	dir := trains + "/" + r
	st, err := trainstate.Status(ctx, env, trains, r)
	if err != nil {
		return nil, fail("can't read the train state of " + repo + " in " + dir + "; look for a damaged state.json under its runs folder.")
	}
	broken := fail("couldn't put together the map of " + repo + " from its train state in " + dir + ".")
	enabled := st.Get("enabled") == true
	open, _ := st.Get("open_train").(*jsontext.Object)
	var travelling *jsontext.Object // {since, cars} of the open train
	if open != nil {
		id := jsontext.Text(open.Get("id"))
		file := dir + "/runs/" + id + "/state.json"
		if travelling = cars(trainstate.ReadObject(file)); travelling == nil {
			return nil, fail("can't read the cars of train " + id + " of " + repo + " in " + file + ".")
		}
	}
	busy := busyRecords(ctx, dir)
	check := trainstate.ReadObject(dir + "/last-check.json")
	settings := trainstate.ReadObject(dir + "/settings.json")
	if settings == nil {
		settings = &jsontext.Object{}
	}

	refs := map[string]string{}
	for _, item := range b.Items {
		refs[jsontext.Lower(item.Ref)] = item.Ref
	}
	var active []board.Item
	for _, item := range b.Items {
		if !item.Archived && !item.Done() && jsontext.Lower(item.Repo) == r {
			active = append(active, item)
		}
	}
	inStatus := func(status string) int {
		n := 0
		for _, item := range active {
			if statusName(item) == status {
				n++
			}
		}
		return n
	}
	eligible := candidates.Eligible(b, repo)
	queued, takeable := 0, 0
	held := map[string]int{}
	for _, item := range eligible {
		if item.Queue != nil {
			queued++
		}
		if hold := candidates.Hold(item); hold == "" {
			takeable++
		} else {
			held[hold]++
		}
	}
	waiting := []any{}
	for _, item := range b.Items {
		if !item.Archived && statusName(item) == "waiting" && jsontext.Lower(item.Repo) == r {
			var w jsontext.Object
			w.Set("ref", item.Ref)
			w.Set("title", item.Title)
			w.Set("for", strings2any(item.WaitingFor()))
			w.Set("url", item.URL)
			waiting = append(waiting, &w)
		}
	}
	next := []any{}
	for _, item := range candidates.Order(repo, candidates.Todo(b, repo), nil) {
		if len(next) == nextMax {
			break
		}
		var n jsontext.Object
		n.Set("ref", item.Ref)
		n.Set("title", item.Title)
		n.Set("why", item.Why)
		n.Set("url", item.URL)
		next = append(next, &n)
	}
	item := func(v any) any {
		if s, ok := v.(string); ok {
			if ref, found := refs[jsontext.Lower(s)]; found {
				return ref
			}
		}
		return v
	}
	car := func(c *jsontext.Object, pr any) *jsontext.Object {
		var o jsontext.Object
		o.Set("pr", pr)
		o.Set("title", title(c.Get("title")))
		o.Set("item", item(c.Get("item")))
		o.Set("url", c.Get("url"))
		return &o
	}

	var hopper, todo, holds jsontext.Object
	holds.Set("needs-owner", held["needs-owner"])
	holds.Set("owner-task", held["owner-task"])
	holds.Set("store-release", held["store-release"])
	holds.Set("wontfix", held["wontfix"])
	todo.Set("takeable", takeable)
	todo.Set("held", &holds)
	hopper.Set("queued", queued)
	hopper.Set("in_progress", inStatus("in progress"))
	hopper.Set("in_review", inStatus("in review"))
	hopper.Set("needs_you", inStatus("needs you"))
	hopper.Set("waiting", inStatus("waiting"))
	hopper.Set("waiting_items", waiting)
	hopper.Set("todo", &todo)
	hopper.Set("next", next)

	var platform jsontext.Object
	var checkedAt any
	if at, ok := number(st, "checked_at"); enabled && ok {
		checkedAt = time.Unix(at, 0).UTC().Format(time.RFC3339)
	}
	platform.Set("checked_at", checkedAt)
	ready, parked := []any{}, []any{}
	if enabled && check != nil {
		list, _ := check.Get("cars").([]any)
		for _, v := range list {
			c, ok := v.(*jsontext.Object)
			if !ok {
				return nil, broken
			}
			pr, ok := prNumber(c.Get("pr"))
			if !ok {
				return nil, broken
			}
			one := car(c, pr)
			if jsontext.Given(c.Get("ready")) {
				ready = append(ready, one)
			} else {
				one.Set("reasons", c.Get("reasons"))
				parked = append(parked, one)
			}
		}
	}
	platform.Set("ready", ready)
	platform.Set("parked", parked)

	var train any
	if open != nil {
		id := open.Get("id")
		var t jsontext.Object
		t.Set("id", id)
		t.Set("phase", open.Get("phase"))
		t.Set("since", travelling.Get("since"))
		t.Set("working", slices.ContainsFunc(busy, func(r *jsontext.Object) bool {
			return r.Get("doing") == "depart" && r.Get("train") == id
		}))
		list := []any{}
		for _, c := range travelling.Get("cars").([]any) {
			c := c.(*jsontext.Object)
			list = append(list, car(c, c.Get("number")))
		}
		t.Set("cars", list)
		t.Set("release_pr", open.Get("release_pr"))
		train = &t
	}
	var assembling any
	if enabled && open == nil {
		for _, r := range busy {
			if r.Get("doing") == "assemble" {
				var a jsontext.Object
				a.Set("id", r.Get("train"))
				a.Set("since", r.Get("since"))
				a.Set("testing", r.Get("testing"))
				assembling = &a
				break
			}
		}
	}
	var last any
	if l, ok := st.Get("last_train").(*jsontext.Object); ok {
		var o jsontext.Object
		for _, key := range []string{"id", "status", "when", "merge_only", "cars", "cause"} {
			o.Set(key, l.Get(key))
		}
		last = &o
	}
	deploy := jsontext.Child(settings, "deploy")
	var destination any
	if url := jsontext.Child(deploy, "verify").Get("version_url"); jsontext.Given(url) {
		text, ok := url.(string)
		if !ok {
			return nil, broken
		}
		var host any
		if m := versionHost.FindStringSubmatch(text); m != nil {
			host = m[1]
		}
		var d jsontext.Object
		d.Set("host", host)
		d.Set("version_url", text)
		d.Set("commit", nil)
		destination = &d
	}

	var o jsontext.Object
	o.Set("repo", repo)
	o.Set("enabled", st.Get("enabled"))
	o.Set("signal", signal(st))
	o.Set("window", ifEnabled(enabled, st.Get("window")))
	var budget any
	if today := st.Get("today"); enabled && today != nil {
		var bo jsontext.Object
		bo.Set("today", today)
		bo.Set("per_day", st.Get("budget"))
		budget = &bo
	}
	o.Set("budget", budget)
	o.Set("hopper", &hopper)
	o.Set("lanes", laneList(active, records))
	o.Set("platform", &platform)
	o.Set("train", train)
	o.Set("assembling", assembling)
	o.Set("last_train", last)
	o.Set("merge_only", deploy.Get("none") == true)
	o.Set("destination", destination)
	return &o, nil
}

var versionHost = regexp.MustCompile(`^https://([^/?#]+)`)

func ifEnabled(enabled bool, v any) any {
	if enabled {
		return v
	}
	return nil
}

// signal is off, stop, go or wait: whether a train may leave now, by the repo's status.
func signal(st *jsontext.Object) string {
	window := jsontext.Child(st, "window")
	switch {
	case st.Get("enabled") != true:
		return "off"
	case st.Get("stopped") != nil:
		return "stop"
	case st.Get("window") != nil && jsontext.Given(window.Get("open")) && st.Get("today") != nil && less(st.Get("today"), st.Get("budget")):
		return "go"
	}
	return "wait"
}

// less is jq's a < b for a number a: a number is above null and the booleans, and below everything else.
func less(a, b any) bool {
	x, ok := float(a)
	if !ok {
		return false
	}
	switch b.(type) {
	case nil, bool:
		return false
	case string, []any, *jsontext.Object:
		return true
	}
	y, ok := float(b)
	return ok && x < y
}

func float(v any) (float64, bool) {
	switch v := v.(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

func statusName(item board.Item) string {
	if item.Status == nil {
		return "todo"
	}
	return jsontext.Lower(*item.Status)
}

func strings2any(list []string) []any {
	out := []any{}
	for _, s := range list {
		out = append(out, s)
	}
	return out
}

// title is a car's title, or null when it has none.
func title(v any) any {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return nil
}

// prNumber is the number in a car's "owner/repo#12".
func prNumber(v any) (any, bool) {
	s, ok := v.(string)
	if !ok {
		return nil, false
	}
	parts := strings.Split(s, "#")
	if len(parts) < 2 {
		return nil, false
	}
	n, err := strconv.ParseFloat(parts[1], 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) { // JSON has no Inf or NaN
		return nil, false
	}
	if n == float64(int64(n)) {
		return int64(n), true
	}
	return json.Number(strconv.FormatFloat(n, 'g', -1, 64)), true
}

// cars returns {since, cars} of an open train's state, or nil when it can't be read.
func cars(state *jsontext.Object) *jsontext.Object {
	if state == nil {
		return nil
	}
	since := state.Get("phase_at")
	if !jsontext.Given(since) {
		phase := state.Get("phase")
		key := phase
		if !jsontext.Given(key) {
			key = ""
		}
		switch stops := state.Get("stops").(type) {
		case nil:
			since = nil
		case *jsontext.Object:
			name, ok := key.(string)
			if !ok {
				return nil
			}
			since = stops.Get(name)
		default:
			return nil
		}
		if !jsontext.Given(since) {
			since = nil
			if phase == "assembled" {
				since = state.Get("created")
			}
		}
	}
	list := []any{}
	switch all := state.Get("cars").(type) {
	case nil:
	case []any:
		for _, v := range all {
			c, ok := v.(*jsontext.Object)
			if !ok {
				return nil
			}
			var one jsontext.Object
			for _, key := range []string{"number", "title", "item", "url"} {
				one.Set(key, c.Get(key))
			}
			list = append(list, &one)
		}
	default:
		if all != false {
			return nil
		}
	}
	var o jsontext.Object
	o.Set("since", since)
	o.Set("cars", list)
	return &o
}

// busyRecords returns {train, doing, since, testing} of each process that works on the repo's trains now,
// oldest first. One that is damaged, or left by a process that was killed, doesn't count: the
// train_busy_json of lib/hopper/cmd_depart.sh.
func busyRecords(ctx context.Context, dir string) []*jsontext.Object {
	var found []*jsontext.Object
	for _, name := range trainstate.Shown(dir) {
		if !strings.HasPrefix(name, "busy.") || !strings.HasSuffix(name, ".json") || !trainstate.IsFile(dir+"/"+name) {
			continue
		}
		record := trainstate.ReadObject(dir + "/" + name)
		if record == nil || !alive(ctx, record) {
			continue
		}
		train, _ := record.Get("train").(string)
		doing := record.Get("doing")
		since, _ := record.Get("since").(string)
		testing, ok := record.Get("testing").([]any)
		if !trainID.MatchString(train) || doing != "assemble" && doing != "depart" || !isDate(since) || !ok ||
			slices.ContainsFunc(testing, func(v any) bool { _, n := float(v); return !n }) {
			continue
		}
		var o jsontext.Object
		o.Set("train", train)
		o.Set("doing", doing)
		o.Set("since", since)
		o.Set("testing", testing)
		found = append(found, &o)
	}
	slices.SortStableFunc(found, func(a, b *jsontext.Object) int {
		return strings.Compare(a.Get("since").(string), b.Get("since").(string))
	})
	return found
}

// alive says whether a busy record's process still runs: the same pid, started at the same time.
func alive(ctx context.Context, record *jsontext.Object) bool {
	n, ok := record.Get("pid").(json.Number)
	if !ok {
		return false
	}
	pid := n.String()
	started, _ := record.Get("started").(string)
	return trainstate.WholePid.MatchString(pid) && lock.Alive(pid) && started != "" && started == trainstate.ProcessStarted(ctx, pid)
}

func isDate(s string) bool {
	_, err := time.Parse("2006-01-02T15:04:05Z", s)
	return err == nil
}

// laneList returns the lane records of the repo's items that the board has In progress, with the board's
// casing, oldest claim first, and by number when two were claimed at once.
func laneList(active []board.Item, records []lanes.Record) []any {
	byRef := map[string]lanes.Record{}
	for _, r := range records {
		byRef[jsontext.Lower(r.Ref)] = r
	}
	type claimed struct {
		record lanes.Record
		number int
	}
	var list []claimed
	for _, item := range active {
		if statusName(item) != "in progress" {
			continue
		}
		if r, ok := byRef[jsontext.Lower(item.Ref)]; ok {
			r.Ref = item.Ref
			list = append(list, claimed{r, item.Number})
		}
	}
	slices.SortStableFunc(list, func(a, b claimed) int {
		if c := strings.Compare(a.record.ClaimedAt, b.record.ClaimedAt); c != 0 {
			return c
		}
		return a.number - b.number
	})
	out := []any{}
	for _, c := range list {
		var o jsontext.Object
		var lane any
		if c.record.Lane != nil {
			lane = *c.record.Lane
		}
		o.Set("lane", lane)
		o.Set("ref", c.record.Ref)
		o.Set("claimed_at", c.record.ClaimedAt)
		out = append(out, &o)
	}
	return out
}
