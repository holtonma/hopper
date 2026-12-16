package wake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
	"github.com/holtonma/hopper/cli/internal/run"
)

// A conductor asks for a fresh context with hopper wake refresh, when a train has ended, and ends its turn. The
// next wake run types /clear into its pane, and then the prompt that starts the conductor again.

const (
	agentFresh    = 11 * 60 // seconds since the last wake run in which its agent counts as alive
	settle        = 15      // seconds for the old context's background waits to end
	maxTries      = 3       // passes that couldn't clear a pane; then the old context goes on
	stuck         = 15 * 60 // seconds after /clear without the prompt, to tell the owner
	between       = 2 * time.Second
	readyTries    = 15               // looks at a pane after /clear, between apart
	readyWait     = 30 * time.Second // and no longer than this, as other panes wait for their turn
	refreshWait   = 60 * time.Second // for the lock: a pass can be busy with another pane
	defaultTokens = 120000
	fewestTokens  = 60000
	restFor       = 30 * 60     // seconds after registering without a refresh for its size
	oldAfter      = 6 * 60 * 60 // seconds after which a context of unknown size counts as large

	clearText = "/clear"
	offText   = "The refresh is off: go on with the conductor's loop at hopper train next."
)

// request is a pane's refresh, in its own file beside the pane's state.
type request struct {
	Repo    string `json:"repo"`
	Since   string `json:"since,omitempty"`
	Trains  string `json:"trains,omitempty"`
	Asked   int64  `json:"asked"`
	Tries   int    `json:"tries,omitempty"`   // passes that couldn't clear the pane
	Off     string `json:"off,omitempty"`     // why the old context goes on instead
	Cleared int64  `json:"cleared,omitempty"` // when /clear was entered
	Told    bool   `json:"told,omitempty"`    // refresh-failed was recorded, before or after /clear
	Typing  string `json:"typing,omitempty"`  // what was sent, until it is entered
	Why     string `json:"why,omitempty"`     // what the log last said it waits for
}

func (r *request) prompt() string {
	text := "/hopper:conductor " + r.Repo
	if r.Since != "" {
		text += " --since " + r.Since
	}
	if r.Trains != "" {
		text += " --trains " + r.Trains
	}
	return text
}

func readRequest(file string) (*request, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	r := &request{}
	if err := json.Unmarshal(text, r); err != nil {
		return nil, err
	}
	// The prompt is typed into a session, so it is made of nothing else than a repo and numbers.
	if !refs.ValidRepo(r.Repo) || r.Since != "" && !digits.MatchString(r.Since) || r.Trains != "" && !digits.MatchString(r.Trains) {
		return nil, fmt.Errorf("%s isn't a refresh request", file)
	}
	return r, nil
}

func (r *request) save(file string) error {
	text, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return files.Publish(file, string(text)+"\n")
}

// drop removes a request; one that isn't there is fine.
func drop(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

var digits = regexp.MustCompile(`^[0-9]{1,15}$`)

// timeNow is the clock, or HOPPER_NOW, for tests.
func timeNow(env run.Env) (int64, error) {
	set := env.Getenv("HOPPER_NOW")
	if set == "" {
		return env.Clock.Now().Unix(), nil
	}
	now, err := strconv.ParseInt(set, 10, 64)
	if err != nil {
		return 0, errors.New("HOPPER_NOW must be a time in seconds, not: " + set)
	}
	return now, nil
}

func passedFile(dir string) string { return filepath.Join(dir, ".passed") }

// refresh is hopper wake refresh.
func refresh(ctx context.Context, args []string, env run.Env) int {
	r := &request{}
	cancel, ifLarge := false, false
	all := len(args)
	for len(args) > 0 {
		switch args[0] {
		case "--cancel", "--if-large":
			cancel = cancel || args[0] == "--cancel"
			ifLarge = ifLarge || args[0] == "--if-large"
			args = args[1:]
			continue
		case "--repo", "--since", "--trains":
		default:
			return env.Fail(run.Usage, "unknown option for wake refresh: "+args[0])
		}
		if len(args) < 2 {
			return env.Fail(run.Usage, args[0]+" needs a value.")
		}
		value := args[1]
		switch {
		case args[0] == "--repo":
			if !refs.ValidRepo(value) {
				return env.Fail(run.Usage, "--repo takes owner/repo: "+value)
			}
			r.Repo = value
		case !digits.MatchString(value):
			return env.Fail(run.Usage, args[0]+" takes a number: "+value)
		case args[0] == "--since":
			r.Since = value
		default:
			r.Trains = value
		}
		args = args[2:]
	}
	if cancel && all > 1 || !cancel && r.Repo == "" {
		return env.Fail(run.Usage, "usage: hopper wake refresh --repo OWNER/REPO [--since N] [--trains N] [--if-large] | --cancel")
	}
	block := env.Getenv("REX_BLOCK")
	if block == "" {
		return env.Fail(run.Nothing, "a refresh needs the conductor to run in a Rex pane (REX_BLOCK); go on without it.")
	}
	dir, err := panes(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	file := env.RefreshFile(block)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return env.Fail(run.Nothing, "no pane is registered with hopper wake; go on without a refresh.")
	}
	if !cancel {
		if code, why := r.allowed(ctx, env, dir, block, ifLarge); code != run.OK {
			return env.Fail(code, why)
		}
	}
	held, err := lock.Take(ctx, env.Clock, filepath.Join(dir, ".run"), refreshWait)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("couldn't lock %s (%v); try again.", dir, err))
	}
	defer func() {
		if err := held.Drop(); err != nil {
			env.Note(fmt.Sprintf("couldn't let go of the lock in %s (%v); the next run clears it.", dir, err))
		}
	}()
	if cancel {
		return cancelled(ctx, env, file, block)
	}
	if r.Asked, err = timeNow(env); err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if err := r.save(file); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't write %s: %v.", file, err))
	}
	return say(env, fmt.Sprintf("%s gets a fresh context within about 5 minutes; end your turn now, and start nothing more", block))
}

func cancelled(ctx context.Context, env run.Env, file, block string) int {
	r, err := readRequest(file)
	if errors.Is(err, os.ErrNotExist) {
		return env.Fail(run.Nothing, "no refresh is waiting for "+block+".")
	}
	sent := err == nil && r.Cleared != 0
	if err == nil && !sent && r.Typing == clearText {
		// Rex can have failed before it typed anything. An unreadable box counts as typed.
		captured, err := rex(ctx, rexLimit, nil, block, []string{"capture"}, "--trim", "--format", "vt")
		scr, box := readBox(captured)
		sent = err != nil || !scr.prompt || box != ""
	}
	if sent {
		return env.Fail(run.Error, clearText+" was already typed in "+block+", so the refresh can't be cancelled.")
	}
	if err := drop(file); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't remove %s: %v.", file, err))
	}
	return say(env, "cancelled the refresh of "+block)
}

// allowed says whether a refresh can be had now: OK, or the exit code and why not.
func (r *request) allowed(ctx context.Context, env run.Env, dir, block string, ifLarge bool) (int, string) {
	const goOn = "; go on without a refresh."
	now, err := timeNow(env)
	if err != nil {
		return run.Error, err.Error() + "."
	}
	v, err := readJSON(paneFile(dir, block))
	pane, ok := v.(*jsontext.Object)
	if err != nil || !ok || text(pane.Get("role")) != "conductor" || text(pane.Get("repo")) != jsontext.Lower(r.Repo) {
		return run.Nothing, fmt.Sprintf("%s isn't registered as a conductor of %s%s", block, r.Repo, goOn)
	}
	if ifLarge {
		large, err := isLarge(env, pane, now)
		if err != nil {
			return run.Error, err.Error() + "."
		}
		if !large {
			return run.Nothing, "this context isn't large yet" + goOn
		}
	}
	passed, err := os.ReadFile(passedFile(dir))
	last, bad := strconv.ParseInt(strings.TrimSpace(string(passed)), 10, 64)
	if err != nil || bad != nil || now-last > agentFresh {
		return run.Nothing, "hopper wake run hasn't run lately, and it types the refresh; set it up with hopper wake install" + goOn
	}
	if programStatus(ctx, block, rexLimit) == "" {
		return run.Nothing, "Rex doesn't report what the program in " + block + " is doing" + goOn
	}
	open, err := trainOpen(ctx, r.Repo)
	if err != nil {
		return run.Error, fmt.Sprintf("can't tell whether a train of %s is open (%v)%s", r.Repo, err, goOn)
	}
	if open {
		return run.Nothing, "a train of " + r.Repo + " is open, or a command is working on one" + goOn
	}
	return run.OK, ""
}

// trainOpen asks hopper train status, which reads the trains folder. An answer that isn't exactly as
// expected is an error, and never "no train".
func trainOpen(ctx context.Context, repo string) (bool, error) {
	out, err := proc.Run(ctx, proc.Cmd{Name: "hopper", Args: []string{"train", "status", repo, "--json"}, Timeout: time.Minute})
	if err != nil {
		return false, err
	}
	var all []map[string]json.RawMessage
	if err := json.Unmarshal(out, &all); err != nil {
		return false, fmt.Errorf("hopper train status gave no list: %w", err)
	}
	if len(all) != 1 {
		return false, fmt.Errorf("hopper train status gave %d repos", len(all))
	}
	var name string
	if err := json.Unmarshal(all[0]["repo"], &name); err != nil || jsontext.Lower(name) != jsontext.Lower(repo) {
		return false, errors.New("hopper train status gave another repo")
	}
	open := false
	for _, key := range []string{"open_train", "working"} {
		value, ok := all[0][key]
		if !ok {
			return false, errors.New("hopper train status doesn't say " + key)
		}
		open = open || string(value) != "null"
	}
	return open, nil
}

// ---- how large a context is

func isLarge(env run.Env, pane *jsontext.Object, now int64) (bool, error) {
	limit := int64(defaultTokens)
	cfg, err := config.Load(env)
	if err != nil {
		return false, err
	}
	if set, ok := cfg.Get("refresh_tokens"); ok {
		limit, err = strconv.ParseInt(set, 10, 64)
		if err != nil || limit < fewestTokens {
			return false, fmt.Errorf("refresh_tokens in %s must be a whole number from %d; fix it there", cfg.File, fewestTokens)
		}
	}
	// Each context registers again. Right after that none is large, or a low limit would refresh for ever.
	since, err := time.Parse(time.RFC3339, text(pane.Get("registered")))
	if err == nil && now-since.Unix() < restFor {
		return false, nil
	}
	if tokens, ok := contextTokens(env); ok {
		return tokens >= limit, nil
	}
	return err == nil && now-since.Unix() >= oldAfter, nil
}

var sessionID = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// contextTokens is how many tokens the last request of this Claude Code session had, from its transcript.
// Nobody promises its format, so no answer is no error.
func contextTokens(env run.Env) (int64, bool) {
	id, base := env.Getenv("CLAUDE_CODE_SESSION_ID"), env.Getenv("CLAUDE_CONFIG_DIR")
	if !sessionID.MatchString(id) {
		return 0, false
	}
	if base == "" {
		base = filepath.Join(env.Getenv("HOME"), ".claude")
	}
	found, err := filepath.Glob(filepath.Join(base, "projects", "*", id+".jsonl"))
	if err != nil || len(found) == 0 {
		return 0, false
	}
	transcript, err := os.ReadFile(found[0])
	if err != nil {
		return 0, false
	}
	lines := strings.Split(string(transcript), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		var line struct {
			Type      string
			Sidechain bool `json:"isSidechain"`
			Message   struct {
				Usage *struct {
					Input  int64 `json:"input_tokens"`
					Read   int64 `json:"cache_read_input_tokens"`
					Create int64 `json:"cache_creation_input_tokens"`
				}
			}
		}
		if !strings.Contains(lines[i], `"usage"`) || json.Unmarshal([]byte(lines[i]), &line) != nil {
			continue
		}
		if u := line.Message.Usage; line.Type == "assistant" && !line.Sidechain && u != nil {
			if sum := u.Input + u.Read + u.Create; sum > 0 { // 0 in a message that Claude Code made itself
				return sum, true
			}
		}
	}
	return 0, false
}

// ---- in a pass

// refresher carries out one pane's request.
type refresher struct {
	*pass
	file, block, who, repo string
	r                      *request
	broken                 bool // rex failed in the last look
}

// refresh carries out the pane's request, when it has one, and says whether it had. limited is for a pane at
// a usage limit, or one that hasn't gone on after it: that comes first, and its time doesn't count.
func (p *pass) refresh(ctx context.Context, block, who, repo string, limited bool) bool {
	file := p.env.RefreshFile(block)
	r, err := readRequest(file)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		p.env.Note(fmt.Sprintf("can't read %s (%v); removed it.", file, err))
		if err := drop(file); err != nil {
			p.env.Note(fmt.Sprintf("can't remove %s (%v); delete it.", file, err))
		}
		return false
	}
	if limited {
		return false
	}
	f := &refresher{pass: p, file: file, block: block, who: who, repo: repo, r: r}
	if r.Cleared == 0 {
		f.old(ctx)
	}
	if r.Cleared != 0 && ctx.Err() == nil {
		f.fresh(ctx)
	}
	return true
}

// old is for a pane with the old context still in it.
func (f *refresher) old(ctx context.Context) {
	if f.now < f.r.Asked+settle {
		return
	}
	box, ready := f.look(ctx, false)
	if ctx.Err() != nil {
		return
	}
	if !ready {
		f.later(ctx, "the pane isn't idle")
		return
	}
	// Our own /clear in the box only lacks Enter; the fresh context finds a train that opened since.
	if f.r.Off == "" && (f.r.Typing != clearText || box != clearText) {
		open, err := trainOpen(ctx, f.r.Repo)
		switch {
		case ctx.Err() != nil:
			return
		case open:
			f.r.Off = "a train is open"
		case f.r.Tries >= maxTries:
			f.r.Off = "it had to wait for too long"
		case err != nil:
			f.later(ctx, fmt.Sprintf("can't tell whether a train is open (%v)", err))
			return
		}
	}
	if f.r.Off != "" {
		if f.enter(ctx, box, offText) && f.done() {
			f.say(f.who + ": no fresh context, " + f.r.Off + "; told it to go on")
		}
		return
	}
	if f.enter(ctx, box, clearText) {
		f.r.Cleared, f.r.Typing, f.r.Why, f.r.Told = f.now, "", "", false
		f.save()
		f.say(f.who + ": sent " + clearText + " for a fresh context")
	}
}

// fresh is for a pane after /clear: nothing but the prompt is missing, so it is tried for ever.
func (f *refresher) fresh(ctx context.Context) {
	start := f.env.Clock.Now()
	for range readyTries {
		if f.env.Clock.Sleep(ctx, between) != nil {
			return
		}
		box, ready := f.look(ctx, true)
		if ctx.Err() != nil {
			return
		}
		if !ready {
			if f.broken || f.env.Clock.Now().Sub(start) >= readyWait {
				break
			}
			continue
		}
		if f.enter(ctx, box, f.r.prompt()) && f.done() {
			f.say(f.who + ": sent " + f.r.prompt())
			return
		}
		break // a draft, or rex failed: not again in this pass
	}
	if f.now >= f.r.Cleared+stuck && !f.r.Told {
		f.tell(ctx, "conductor "+f.block+" was cleared, but hopper can't start it again; type there: "+f.r.prompt())
	}
	f.wait("cleared, but the prompt couldn't be entered yet")
}

// later notes that this pass couldn't clear the pane. The conductor was told to do nothing until then, so
// after some passes the owner hears of it.
func (f *refresher) later(ctx context.Context, why string) {
	f.r.Tries++
	f.wait(why)
	if f.save() && f.r.Tries >= maxTries && !f.r.Told {
		f.tell(ctx, "conductor "+f.block+" runs no trains: it waits for a fresh context, but "+why+"; look at its pane")
	}
}

// tell records refresh-failed, once.
func (f *refresher) tell(ctx context.Context, text string) {
	f.r.Told = true
	if f.save() {
		f.record(ctx, "refresh-failed", f.repo, text)
	}
}

// wait says in the log, once, what the request waits for.
func (f *refresher) wait(why string) {
	if f.r.Why != why {
		f.r.Why = why
		if f.save() {
			f.say(f.who + ": a fresh context waits: " + why)
		}
	}
}

// gone says whether the request isn't there any more: the pane registered again or was unregistered, neither
// of which takes the lock. It must not come back, nor be carried out.
func (f *refresher) gone() bool {
	r, err := readRequest(f.file)
	return errors.Is(err, os.ErrNotExist) || err == nil && r.Asked != f.r.Asked
}

func (f *refresher) save() bool {
	if f.gone() {
		return false
	}
	if err := f.r.save(f.file); err != nil {
		f.env.Note(fmt.Sprintf("couldn't write %s (%v); trying again next run.", f.file, err))
		return false
	}
	return true
}

func (f *refresher) done() bool {
	if err := drop(f.file); err != nil {
		f.env.Note(fmt.Sprintf("can't remove %s (%v); delete it.", f.file, err))
		return false
	}
	return true
}

// look says whether the pane is idle on two reads, and what is in its input box. Without a report of what
// the program does, which counts only after /clear, both reads must show the same.
func (f *refresher) look(ctx context.Context, cleared bool) (box string, idle bool) {
	var before screen
	f.broken = false
	for i := range 2 {
		if i > 0 && f.env.Clock.Sleep(ctx, between) != nil {
			return "", false
		}
		captured, err := rex(ctx, rexLimit, nil, f.block, []string{"capture"}, "--trim", "--format", "vt")
		if err != nil {
			f.broken = true
			return "", false
		}
		scr, typed := readBox(captured)
		status := programStatus(ctx, f.block, rexLimit)
		if !scr.prompt || scr.auto || busy(status) || f.banners.match(scr.line) || status == "" && !cleared {
			return "", false
		}
		if i > 0 && (typed != box || status == "" && scr.above != before.above) {
			return "", false
		}
		before, box = scr, typed
	}
	return box, true
}

// enter types a text into an idle pane and presses Enter. When an earlier pass typed it, only Enter is
// missing. Anything else in the box is a person's draft.
func (f *refresher) enter(ctx context.Context, box, what string) bool {
	if f.gone() {
		return false
	}
	typed := box != "" && f.r.Typing == what && box == strings.Join(strings.Fields(what), "")
	if box != "" && !typed {
		f.later(ctx, "there is a draft in the input box")
		return false
	}
	// From here on a signal waits, or it could leave the text without Enter.
	ctx = context.WithoutCancel(ctx)
	if !typed {
		f.r.Typing = what
		if !f.save() {
			return false
		}
		if _, err := rex(ctx, rexLimit, nil, f.block, []string{"send"}, what); err != nil {
			f.env.Note(fmt.Sprintf("couldn't type in %s; trying again next run.", f.block))
			return false
		}
	}
	if _, err := rex(ctx, rexLimit, nil, f.block, []string{"send-key"}, "enter"); err != nil {
		f.env.Note(fmt.Sprintf("typed %q in %s but couldn't press Enter; trying again next run.", what, f.block))
		return false
	}
	return true
}
