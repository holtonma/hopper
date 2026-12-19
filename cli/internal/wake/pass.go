package wake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"math/bits"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	lockLimit  = 6 * time.Second
	stillFor   = 60   // seconds between two sightings of a screen that prove it stands still
	unreadable = 1800 // seconds to wait for a reset whose time can't be read
	afterReset = 120  // seconds after the reset to send continue
	sameAgain  = 3600 // seconds after which the banner that continue was sent for is a new limit
)

// pass is one pass over the registered panes: it notes new usage limits, and sends "continue" to a pane
// whose limit has reset (2 minutes after the reset, at most once per reset). Typing into a working session
// is worse than missing a limit, so a pane counts as stopped only when the banner is the last thing above
// an empty prompt and two runs saw the same screen.
type pass struct {
	env     run.Env
	now     int64
	zone    *time.Location
	banners *banners
	code    int
}

func runPass(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "usage: hopper wake run")
	}
	if !proc.Find("rex") {
		return env.Fail(run.Error, "rex isn't on PATH; hopper wake run needs it.")
	}
	dir, err := panes.Dir(env)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return run.OK // no pane was ever registered
	}
	p := &pass{env: env, zone: localZone(env)}
	if p.now, err = env.Unix(); err != nil {
		return env.Fail(run.Error, err.Error())
	}
	ctx, stop := untilSignal(ctx)
	defer stop()
	// One pass at a time: two at once (the timer and an old cron line) would both send "continue".
	held, err := lock.Take(ctx, env.Clock, filepath.Join(dir, ".run"), lockLimit)
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return stopped(ctx)
	case errors.Is(err, lock.ErrHeld):
		env.Note("another hopper wake run is still going; this one did nothing.")
		return run.OK
	default:
		return env.Fail(run.Error, fmt.Sprintf("can't write in %s; check its permissions.", dir))
	}
	defer func() {
		if err := held.Drop(); err != nil {
			env.Note(fmt.Sprintf("couldn't let go of the lock in %s (%v); the next run clears it.", dir, err))
		}
	}()
	// Shows wake refresh that someone is there to carry it out.
	if err := files.Publish(passedFile(dir), fmt.Sprintln(p.now)); err != nil {
		env.Note(fmt.Sprintf("couldn't note this run (%v), so no conductor gets a fresh context.", err))
	}
	p.banners = configured(env)
	registered, err := panes.Files(dir)
	if err != nil {
		return env.Fail(run.Error, err.Error()+".")
	}
	for _, file := range registered {
		p.pane(ctx, file)
		if ctx.Err() != nil {
			return stopped(ctx)
		}
	}
	return p.code
}

// ---- signals

type signalled struct{ syscall.Signal }

func (s signalled) Error() string { return "stopped by " + s.Signal.String() }

// untilSignal returns a context that ends at Ctrl-C or TERM, so that the lock is let go of: a mark that
// stays could get a living owner when its pid is given out again.
func untilSignal(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		select {
		case s := <-signals:
			if s, ok := s.(syscall.Signal); ok {
				cancel(signalled{s})
			}
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(signals)
		cancel(nil)
	}
}

// stopped is the exit code of a pass that its context ended: 130 for Ctrl-C and 143 for TERM.
func stopped(ctx context.Context) int {
	if s, ok := errors.AsType[signalled](context.Cause(ctx)); ok {
		return 128 + int(s.Signal)
	}
	return run.Error
}

// ---- one pane

func (p *pass) say(text string) { p.code = max(p.code, say(p.env, text)) }

// save writes a pane's state, which the caller made with Compact or Indent, and says when it can't.
func (p *pass) save(file, text string) bool {
	if err := files.Publish(file, text+"\n"); err != nil {
		p.env.Note(fmt.Sprintf("couldn't write %s (%v); trying again next run.", file, err))
		return false
	}
	return true
}

// record adds an event. A signal doesn't keep it from being written: what it tells has happened.
func (p *pass) record(ctx context.Context, kind, repo, text string) {
	events.Append(context.WithoutCancel(ctx), p.env, events.Event{Kind: kind, Repo: repo, Text: text})
}

func (p *pass) pane(ctx context.Context, file string) {
	v, err := panes.ReadJSON(file)
	st, ok := v.(*jsontext.Object)
	if err != nil || !ok || !jsontext.Given(st.Get("block")) {
		if err := os.Remove(file); err != nil { // unreadable: register the pane again
			p.env.Note(fmt.Sprintf("can't read %s, nor remove it (%v); delete it.", file, err))
		}
		return
	}
	block := jsontext.Text(st.Get("block"))
	who := block + " (" + jsontext.Text(st.Get("role")) + ")"
	captured, problem := panes.Capture(ctx, block, rexLimit)
	if ctx.Err() != nil {
		return
	}
	if problem != nil {
		if !problem.NotFound {
			p.env.Note(fmt.Sprintf("couldn't read %s with rex (%s); it stays registered, trying again next run.", block, problem.Text))
		} else if err := os.Remove(file); err != nil {
			p.env.Note(fmt.Sprintf("%s is gone, but %s can't be removed (%v); delete it.", block, file, err))
		} else {
			if err := drop(p.env.RefreshFile(block)); err != nil {
				p.env.Note(fmt.Sprintf("can't remove the refresh of %s (%v); delete it.", block, err))
			}
			p.say(block + " is gone; unregistered it")
		}
		return
	}
	scr := panes.ReadScreen(captured)
	paused, _ := st.Get("paused").(*jsontext.Object)
	sent := paused != nil && paused.Get("sent") == true
	banner := p.banners.match(scr.Line)
	if p.refresh(ctx, block, who, text(st.Get("repo")), banner || paused != nil) || ctx.Err() != nil {
		return
	}
	limit := scr.Prompt && banner
	status := ""
	if limit && !scr.Auto || sent {
		status = panes.ProgramStatus(ctx, block, rexLimit)
		if ctx.Err() != nil { // no answer isn't "idle" then
			return
		}
	}
	if !limit || scr.Auto || panes.Busy(status) {
		working := sent && !banner && (status == "working" || scr.Interrupt)
		// The banner that "continue" was sent for can stay the last message for a while, also above a
		// draft: the proof comes after it.
		pending := sent && banner && p.sameBanner(paused, scr.Line)
		p.goingOn(ctx, file, st, scr, who, working, pending)
		return
	}
	p.atLimit(ctx, file, st, scr, who)
}

// goingOn is for a pane that isn't stopped at a limit: it forgets the pause, unless that is pending: then
// "continue" was sent, and its banner is still there. working says that "continue" was sent and that the
// session shows it is working again.
func (p *pass) goingOn(ctx context.Context, file string, st *jsontext.Object, scr panes.Screen, who string, working, pending bool) {
	before := jsontext.Compact(st)
	near := ""
	if scr.Near != "" {
		near = sum(scr.Near)
	}
	// Say once which limit words were passed over, so that a banner hopper doesn't know shows in the log.
	// Not the banner that "continue" was just sent for, still in view above it.
	if near != "" && near != text(st.Get("near")) {
		handled := ""
		if paused, ok := st.Get("paused").(*jsontext.Object); ok && jsontext.Given(paused.Get("sent")) {
			handled = text(paused.Get("line"))
		}
		if handled == "" || !strings.HasSuffix(scr.Near, handled) {
			p.say(who + ": limit words on screen, but not a limit banner over an empty, idle prompt; left alone: " + run.OneLine(scr.Near))
		}
	}
	if !pending {
		st.Set("paused", nil)
	}
	for _, key := range []string{"screen", "screen_at", "near"} {
		st.Delete(key)
	}
	if near != "" {
		st.Set("near", near)
	}
	if after := jsontext.Compact(st); after != before && !p.save(file, after) {
		return
	}
	if working {
		p.record(ctx, "resumed", text(st.Get("repo")), names(st)+" is working again after its usage limit")
	}
}

// atLimit is for a pane with a limit banner above an empty, idle prompt.
func (p *pass) atLimit(ctx context.Context, file string, st *jsontext.Object, scr panes.Screen, who string) {
	above := sum(scr.Above)
	since, ok := number(st.Get("screen_at"))
	if above != text(st.Get("screen")) || !ok {
		st.Set("screen", above)
		st.Set("screen_at", int(p.now))
		p.save(file, jsontext.Indent(st))
		return
	}
	if p.now < since+stillFor {
		return // a run right after another proves nothing
	}
	line, onDate := scr.Line, dated(scr.Line)
	sentFor, _ := st.Get("sent_dated").([]any)
	// A date never means another day, so one "continue" is all it gets.
	if onDate && slices.Contains(sentFor, any(line)) {
		return
	}
	paused, _ := st.Get("paused").(*jsontext.Object)
	if paused == nil || p.another(paused, line, onDate) {
		p.note(ctx, file, st, line, since, who)
		return
	}
	if text(paused.Get("line")) == "" {
		paused.Set("line", line)
		if !p.save(file, jsontext.Compact(st)) {
			return
		}
	}
	reset, ok := number(paused.Get("reset"))
	if paused.Get("sent") == true || !ok || p.now < reset+afterReset {
		return
	}
	p.resume(ctx, file, st, paused, line, onDate, who)
}

// another says whether a banner is for another limit than the pause that was noted. A pause belongs to its
// banner: another text is a new limit, sent or not.
func (p *pass) another(paused *jsontext.Object, line string, onDate bool) bool {
	if !p.sameBanner(paused, line) {
		return true
	}
	// The same text still there an hour after "continue" was sent is a new limit at the same clock time, a
	// day later.
	from, ok := number(paused.Get("sent_at"))
	if !ok {
		from, _ = number(paused.Get("reset"))
	}
	return paused.Get("sent") == true && !onDate && p.now >= from+sameAgain
}

// sameBanner says whether a pause was noted for this banner.
func (p *pass) sameBanner(paused *jsontext.Object, line string) bool {
	if noted := text(paused.Get("line")); noted != "" {
		return noted == line
	}
	// Noted by an older hopper, which didn't keep the text: the same limit only if it resets at the same time.
	reset, _ := number(paused.Get("reset"))
	seen, _ := number(paused.Get("seen"))
	again, ok := resetTime(line, seen, p.zone)
	return paused.Get("guessed") != true && ok && again == reset
}

// note notes a new limit.
func (p *pass) note(ctx context.Context, file string, st *jsontext.Object, line string, seen int64, who string) {
	// Counted from when this screen was first seen: the reset may have passed since.
	reset, ok := resetTime(line, seen, p.zone)
	guessed := ""
	if !ok {
		reset = seen + unreadable
		guessed = " (reset time unreadable; trying then)"
	}
	layout := "15:04"
	if reset-p.now > day {
		layout = "2006-01-02 15:04"
	}
	when := time.Unix(reset, 0).In(p.zone).Format(layout)
	paused := &jsontext.Object{}
	paused.Set("reset", int(reset))
	paused.Set("reset_local", when)
	paused.Set("guessed", !ok)
	paused.Set("seen", int(seen))
	paused.Set("sent", false)
	paused.Set("line", line)
	st.Set("paused", paused)
	if !p.save(file, jsontext.Indent(st)) {
		return
	}
	p.record(ctx, "paused", text(st.Get("repo")), names(st)+" hit a usage limit; it resumes after "+when+guessed)
	p.say(who + ": usage limit, resuming after " + when)
}

// resume types continue. That is no proof that the session goes on: the event for that is written when a
// later run sees it working (goingOn).
func (p *pass) resume(ctx context.Context, file string, st, paused *jsontext.Object, line string, onDate bool, who string) {
	if ctx.Err() != nil {
		return
	}
	// From here to the state file a signal waits, or it could leave "continue" typed without Enter.
	ctx = context.WithoutCancel(ctx)
	block := jsontext.Text(st.Get("block"))
	if _, err := panes.Rex(ctx, rexLimit, nil, block, []string{"send"}, "continue"); err != nil {
		p.env.Note(fmt.Sprintf("couldn't send continue to %s; trying again next run.", block))
		return
	}
	if _, err := panes.Rex(ctx, rexLimit, nil, block, []string{"send-key"}, "enter"); err != nil {
		p.env.Note(fmt.Sprintf("typed continue in %s but couldn't press Enter; press it there.", block))
		return
	}
	paused.Set("sent", true)
	paused.Set("sent_at", int(p.now))
	st.Delete("screen")
	st.Delete("screen_at")
	if onDate {
		sentFor, _ := st.Get("sent_dated").([]any)
		st.Set("sent_dated", append(sentFor, line))
	}
	if err := files.Publish(file, jsontext.Indent(st)+"\n"); err != nil {
		p.env.Note(fmt.Sprintf("sent continue to %s, but couldn't write %s (%v), so it may be sent again; check that folder.", block, file, err))
		return
	}
	p.record(ctx, "continued", text(st.Get("repo")), names(st)+": sent continue after its usage limit")
	p.say(who + ": sent continue")
}

// names is how events name a pane: its role and its block.
func names(st *jsontext.Object) string {
	return jsontext.Text(st.Get("role")) + " " + jsontext.Text(st.Get("block"))
}

// text returns a value as text, and "" for none.
func text(v any) string {
	if !jsontext.Given(v) {
		return ""
	}
	return jsontext.Text(v)
}

// number returns a whole number from a state file.
func number(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

// sum is what the cksum command says of a text without the line ends at its end: CRC-LENGTH. The state
// files keep these, so a pause that an older hopper noted goes on.
func sum(text string) string {
	data := []byte(strings.TrimRight(text, "\n"))
	size := len(data)
	for n := size; n > 0; n >>= 8 {
		data = append(data, byte(n))
	}
	// cksum's CRC is the usual one with the bits of each byte, and of the result, the other way round.
	// The usual one starts from all ones and cksum from zero, hence the odd start.
	for i := range data {
		data[i] = bits.Reverse8(data[i])
	}
	crc := bits.Reverse32(crc32.Update(^uint32(0), crc32.IEEETable, data))
	return strconv.FormatUint(uint64(crc), 10) + "-" + strconv.Itoa(size)
}
