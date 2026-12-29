package train

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/settings"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// fetchWithin is how long git may take to fetch the heads of the cars.
const fetchWithin = 5 * time.Minute

// gate is what decides whether a train of a repo may depart, and which cars are ready for one. It is all read
// from GitHub and git each time: what it keeps (last-check.json and settings.json) is only for showing.
type gate struct {
	// writing, when set, is taken around what the gate writes and given back after: depart's mark in the train lock.
	writing func() (func(), error)
	ctx     context.Context
	env     run.Env
	client  *gh.Client
	repo    string // as it was written
	trains  string // the folder of all that hopper keeps about trains
	dir     string // the repo's folder in it

	branch   string // the default one
	checkout string // the main checkout, or "" when there is none
	// noLook says that looking for the checkout failed, so nobody knows whether there is one.
	noLook   bool
	settings *settings.Settings // nil when they are missing or not valid
	text     string             // the settings as they were written, or ""
	errs     []string           // what is wrong with the settings
	stopped  any
	window   settings.Window
	problems []string // why no train may depart
	hard     []string // those that won't go away by waiting: all but a closed window
	board    *board.Board
	cars     []*car
}

// runGate looks at a repo. An error is the sentence for the user.
func runGate(ctx context.Context, env run.Env, repo string) (*gate, error) {
	return runGateWriting(ctx, env, repo, nil)
}

// runGateWriting is runGate with writing taken around each of its writes (gate.writing).
func runGateWriting(ctx context.Context, env run.Env, repo string, writing func() (func(), error)) (*gate, error) {
	state, err := env.StateDir()
	if err != nil {
		return nil, errors.New(err.Error() + ".")
	}
	trains := state + "/trains"
	g := &gate{
		ctx: ctx, env: env, client: gh.New(env), repo: repo, trains: trains, dir: trains + "/" + jsontext.Lower(repo),
		window: settings.Window{Reason: "settings not read"}, writing: writing,
	}
	branch, pulls, err := g.client.TrainPulls(ctx, repo)
	if err != nil {
		return nil, errors.New("can't read " + repo + "'s pull requests. Check the repo and gh auth status.")
	}
	if branch == "" {
		return nil, errors.New("can't read " + repo + "'s default branch.")
	}
	g.branch = branch
	pulls = slices.DeleteFunc(pulls, func(p gh.TrainPull) bool { return p.Base != branch })
	g.readSettings()
	if err := g.registry(); err != nil {
		return nil, err
	}
	if g.settings != nil {
		g.depart()
	}
	if g.board, err = loadBoard(ctx, env, g.client); err != nil {
		return nil, err
	}
	g.findCars(pulls)
	g.findCheckout()
	g.fetch()
	for _, c := range g.cars {
		g.look(c)
	}
	if ctx.Err() != nil { // what was cut off must not pass for an answer
		return nil, errors.New("stopped before all of " + repo + "'s cars were checked.")
	}
	g.keep()
	return g, nil
}

func loadBoard(ctx context.Context, env run.Env, client *gh.Client) (*board.Board, error) {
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

// problem adds one that waiting doesn't solve.
func (g *gate) problem(text string) {
	g.problems = append(g.problems, text)
	g.hard = append(g.hard, text)
}

// readSettings reads the settings at GitHub, on the default branch.
func (g *gate) readSettings() {
	text, err := g.client.SettingsFile(g.ctx, g.repo, g.branch)
	switch {
	case errors.Is(err, gh.ErrMissing):
		g.errs = []string{"no " + gh.SettingsPath + " on " + g.branch}
	case err != nil:
		g.errs = []string{"couldn't read " + gh.SettingsPath + " from GitHub"}
	default:
		s, problems := settings.Parse(text)
		if len(problems) == 0 {
			g.settings, g.text = s, strings.TrimRight(text, "\n")
			return
		}
		g.errs = strings.Split(lines(problems), "\n")
	}
	g.problem("settings: " + strings.Join(g.errs, ";"))
}

// registry looks whether trains are on here for the repo, and whether they are stopped.
func (g *gate) registry() error {
	if !trainstate.IsFile(g.dir + "/enabled") {
		g.problem("not enabled: the owner runs hopper train enable " + g.repo)
	} else if g.settings != nil {
		if err := g.refreshBlock(); err != nil {
			return err
		}
	}
	if g.stopped = trainstate.Stopped(g.trains, g.dir); g.stopped != nil {
		g.problem("stopped: " + jsontext.Text(g.stopped.(*jsontext.Object).Get("reason")))
	}
	return nil
}

// refreshBlock writes what the guard reserves for train depart. Only valid settings come here, and the list never
// goes down to nothing.
func (g *gate) refreshBlock() error {
	if g.writing != nil {
		done, err := g.writing()
		if err != nil {
			return err
		}
		defer done()
	}
	block, file := g.settings.Block(), g.dir+"/block"
	if info, err := os.Stat(file); block == "" && err == nil && info.Size() > 0 {
		return nil
	}
	if block != "" {
		block += "\n"
	}
	if err := files.Publish(file, block); err != nil {
		return errors.New("can't write " + file)
	}
	return nil
}

// depart looks whether the settings let a train depart now.
func (g *gate) depart() {
	if perl := perlProblem(g.settings); perl != "" {
		g.problem(perl)
	}
	if g.window = g.settings.Window(g.env.Clock.Now()); !g.window.Open {
		g.problems = append(g.problems, "window "+g.window.String())
	}
	if g.settings.MergeOnly() {
		if why := branchChecksProblem(g.ctx, g.env, g.client, g.repo, g.branch, g.settings.Required(), g.settings.OptionalWhenSkipped()); why != "" {
			g.problem(why)
		}
	}
}

// perlProblem says why this machine can't watch failed CI for a deploy (deploy.rerun_failed_ci), or nothing.
// Depart, which is shell until #100, needs perl for that.
func perlProblem(s *settings.Settings) string {
	if !s.RerunsCI() || proc.Find("perl") {
		return ""
	}
	return "perl is missing, and deploy.rerun_failed_ci needs it; install perl (apt install perl), or turn the setting off"
}

// findCheckout looks for the repo's checkout here. stderr gets the reason of a failure, which can name folders
// of this machine: a problem can end up on GitHub.
func (g *gate) findCheckout() {
	quiet := g.env // a note about which checkout it took doesn't belong here
	quiet.Stderr = io.Discard
	cfg, err := config.Load(g.env)
	if err == nil {
		g.checkout, err = checkout.Find(g.ctx, quiet, cfg, g.repo)
	}
	if err == nil && strings.Contains(g.checkout, "\n") {
		// The shell commands can't use it: cut short, it can be the folder of another repo.
		err = errors.New("the checkout of " + g.repo + " has a line end in its path, which hopper can't use; rename the folder.")
	}
	if err == nil || errors.Is(err, checkout.ErrNone) {
		return
	}
	g.checkout, g.noLook = "", true
	g.env.Note(err.Error())
	g.problem("couldn't look for the local checkout; hopper where " + g.repo + " says why")
}

// fetch gets the default branch and the cars' heads, for the review records and the merge rules. Those compare
// commits, so a fetch that fails only means that some can't be compared.
func (g *gate) fetch() {
	if g.checkout == "" {
		return
	}
	heads := []string{}
	for _, c := range g.cars {
		heads = append(heads, "refs/heads/"+c.pull.Branch)
	}
	slices.Sort(heads)
	args := append([]string{"fetch", "-q", "origin", "refs/heads/" + g.branch}, slices.Compact(heads)...)
	vars, err := checkout.NoPrompt(g.ctx, g.env, g.checkout)
	if err == nil {
		git := checkout.Git{Dir: g.checkout, Args: args, Env: vars, Limit: fetchWithin, Writes: true}
		err = git.Run(g.ctx)
	}
	if err != nil {
		g.env.Note(fmt.Sprintf("couldn't fetch from %s; using what %s already has.", g.repo, g.checkout))
	}
}

// ready counts the cars that are ready.
func (g *gate) ready() int {
	n := 0
	for _, c := range g.cars {
		if c.ready() {
			n++
		}
	}
	return n
}

// answer is what train check --json prints, without its warnings.
func (g *gate) answer() *jsontext.Object {
	cars := []any{}
	for _, c := range g.cars {
		cars = append(cars, c.public())
	}
	var o jsontext.Object
	o.Set("repo", g.repo)
	o.Set("default_branch", g.branch)
	o.Set("ok", len(g.problems) == 0)
	o.Set("problems", list(g.problems))
	o.Set("settings_errors", list(slices.DeleteFunc(slices.Clone(g.errs), func(e string) bool { return e == "" })))
	o.Set("stopped", g.stopped)
	o.Set("window", trainstate.WindowJSON(g.window))
	o.Set("cars", cars)
	o.Set("ready", g.ready())
	return &o
}

// list returns texts as a JSON list.
func list(texts []string) []any {
	all := []any{}
	for _, text := range texts {
		all = append(all, text)
	}
	return all
}

// keep keeps the answer for train status and the status line, for a repo that has a folder here. None of it
// may fail a check.
func (g *gate) keep() {
	if info, err := os.Stat(g.dir); err != nil || !info.IsDir() {
		return
	}
	if g.writing != nil {
		done, err := g.writing()
		if err != nil {
			return // what isn't kept is only missing from what is shown; depart stops on the same problem
		}
		defer done()
	}
	was := "0" // with no last check, zero isn't news
	if last := trainstate.ReadObject(g.dir + "/last-check.json"); last != nil {
		if n, ok := last.Get("ready").(json.Number); ok {
			was = n.String()
		}
	}
	answer := g.answer()
	answer.Set("checked_at", json.Number(strconv.FormatInt(g.env.Clock.Now().Unix(), 10)))
	ready := g.ready()
	err := files.Publish(g.dir+"/last-check.json", jsontext.Compact(answer)+"\n")
	if err == nil && strconv.Itoa(ready) != was {
		notify, text := false, fmt.Sprintf("%d cars ready", ready)
		if ready == 1 {
			text = "1 car ready"
		}
		events.Append(g.ctx, g.env, events.Event{Kind: "ready", Repo: jsontext.Lower(g.repo), Text: text, Notify: &notify})
	}
	if g.settings != nil {
		// What can't be kept is only missing from what is shown.
		_ = files.Publish(g.dir+"/settings.json", g.text+"\n")
	}
}

// RunGate prints all that the gate found as one JSON object. It is for assemble and depart, which are shell until
// #100 (train_gate in lib/hopper/cmd_train.sh). board is what it read of the project: depart falls back on it when
// GitHub can't give a newer one after the deploy.
func RunGate(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 1 || !refs.ValidRepo(args[0]) {
		return env.Fail(run.Usage, "train-gate takes one owner/repo.")
	}
	if !gh.Installed() {
		return env.Fail(run.Error, noGH)
	}
	g, err := runGate(ctx, env, args[0])
	if err != nil {
		return env.Fail(run.Error, err.Error())
	}
	text, err := json.Marshal(g.board)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't pass the project on: %v.", err))
	}
	cars := []any{}
	for _, c := range g.cars {
		cars = append(cars, c.whole())
	}
	var o jsontext.Object
	o.Set("gate", g.answer())
	o.Set("cars", cars)
	o.Set("hard", list(g.hard))
	o.Set("default_branch", g.branch)
	o.Set("checkout", g.checkout)
	o.Set("settings", g.text)
	o.Set("send_back", sendBack(g.cars))
	o.Set("excluded", excluded(g.cars))
	o.Set("board", jsontext.ParseObject(text))
	return say(env, jsontext.Compact(&o))
}

const noGH = "gh is needed (https://cli.github.com)."
