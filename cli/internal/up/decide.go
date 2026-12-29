package up

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/restart"
)

// pane is what runs in one block.
type pane struct {
	procs  panes.Processes
	record *panes.Resume
}

func (u *upper) look(block string) (pane, error) {
	procs, err := panes.Process(u.ctx, rexLimit, block)
	if err != nil {
		return pane{}, err
	}
	record, err := panes.ResumeRecord(u.ctx, rexLimit, block)
	return pane{procs, record}, err
}

func (u *upper) session(id string) *panes.Session {
	for i := range u.sessions {
		if u.sessions[i].ID == id {
			return &u.sessions[i]
		}
	}
	return nil
}

// one decides about a record and acts on it. It says whether the record is still kept.
func (u *upper) one(r *restart.Record) bool {
	s := u.session(r.Session)
	if s == nil {
		if r.Pending {
			return u.reopen(r, false, "hopper ended its session, and opening it again didn't finish")
		}
		u.add(closed, r, "Rex no longer has its session, so it stays closed")
		u.drop(r)
		return false
	}
	if s.Label != r.Name {
		u.add(leftAlone, r, "that session is named %s now, so it isn't the one hopper recorded", s.Label)
		return true
	}
	blocks, err := panes.Blocks(u.ctx, rexLimit, r.Session)
	if err != nil {
		u.add(leftAlone, r, "rex couldn't list its panes (%v)", err)
		return true
	}
	if !slices.Contains(blocks, r.Block) {
		u.add(leftAlone, r, "its Claude pane %s isn't in that session any more", r.Block)
		return true
	}
	claudePane, err := u.look(r.Block)
	if err != nil {
		u.add(leftAlone, r, "rex couldn't tell what runs in its Claude pane (%v)", err)
		return true
	}
	claude := claudePane.procs.Claude(claudePane.record)
	switch {
	case claude == nil && claudePane.procs.AtPrompt(claudePane.record):
		if why := u.othersBusy(r, blocks); why != "" {
			u.add(leftAlone, r, "Claude didn't come back, but %s", why)
			return true
		}
		return u.reopen(r, true, "Claude didn't come back")
	case claude == nil:
		u.add(leftAlone, r, "%s runs in its Claude pane", program(claudePane.procs))
		return true
	case r.PID == nil:
		u.add(leftAlone, r, "Claude runs in it, and hopper can't tell whether it started again after a restart")
		return true
	case *r.PID == claude.PID:
		u.add(running, r, "Claude runs in it, as before")
		return true
	}
	// Rex started Claude again: a restart.
	if u.question(r.Block) {
		u.add(waiting, r, "Rex resumed Claude, and a trust or permission question is on its screen; answer it in that pane")
		return true
	}
	if missing := u.missing(r, claudePane, claude); missing != "" {
		if u.dry {
			if info, err := os.Stat(r.Dir); err != nil || !info.IsDir() {
				u.add(leftAlone, r, "Rex resumed it without %s, but its folder %s is gone", missing, r.Dir)
				return true
			}
			u.add(would, r, "Rex resumed it without %s, so once Claude is idle: %s", missing, shown(openArgs(r, u.note(r), u.laneItem(r) != "")))
			return true
		}
		if !u.idle(r.Block) {
			u.add(leftAlone, r, "Rex resumed it without %s, and Claude is busy, so hopper left it", missing)
			return true
		}
		if why := u.othersBusy(r, blocks); why != "" {
			u.add(leftAlone, r, "Rex resumed it without %s, but %s", missing, why)
			return true
		}
		return u.reopen(r, true, "Rex resumed it without "+missing)
	}
	note := u.note(r)
	if u.dry {
		u.add(would, r, "tell it, once Claude is idle: %s", note)
		return true
	}
	switch u.idleWithin(r.Block, idleReads) {
	case asked:
		u.add(waiting, r, "Rex resumed Claude, and a trust or permission question is on its screen; answer it in that pane")
		return true
	case notYet:
		u.add(cameBack, r, "Rex resumed it, but Claude stayed busy, so it wasn't told; tell it yourself: %s", note)
		return true
	}
	if err := panes.Send(u.ctx, rexLimit, r.Block, note); err != nil {
		u.add(cameBack, r, "Rex resumed it, but rex couldn't type the note (%v); tell it yourself: %s", err, note)
		return true
	}
	r.PID, r.Recorded = &claude.PID, u.now()
	if err := restart.Save(u.env, r); err != nil {
		u.env.Note(fmt.Sprintf("can't update the record of %s (%v).", r.Name, err))
	}
	u.add(cameBack, r, "Rex resumed it with its settings, and it was told that the machine restarted")
	return true
}

func (u *upper) drop(r *restart.Record) {
	if u.dry {
		return
	}
	if err := restart.Drop(u.env, r.Session); err != nil {
		u.env.Note(fmt.Sprintf("can't remove the record of %s (%v); delete it.", r.Name, err))
	}
}

// program names what runs in a pane.
func program(p panes.Processes) string {
	for _, one := range []*panes.Proc{p.Foreground, p.Child} {
		if one != nil && one.Name != "" {
			return one.Name
		}
	}
	return "something hopper can't name"
}

// othersBusy says why a pane of the session other than Claude's runs something, or "".
func (u *upper) othersBusy(r *restart.Record, blocks []string) string {
	for _, block := range blocks {
		if block == r.Block {
			continue
		}
		p, err := u.look(block)
		if err != nil {
			return fmt.Sprintf("rex couldn't tell what runs in its pane %s (%v)", block, err)
		}
		if !p.procs.AtPrompt(p.record) {
			what := "its review pane"
			if block != r.Pane {
				what = "its pane " + block
			}
			return program(p.procs) + " runs in " + what
		}
	}
	return ""
}

// environOf is the environment of a process, and whether it could be read: on Linux from /proc, elsewhere never.
var environOf = func(pid int) ([]string, bool) {
	if runtime.GOOS != "linux" {
		return nil, false
	}
	text, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil, false
	}
	return strings.Split(strings.TrimRight(string(text), "\x00"), "\x00"), true
}

// missing names the rex-pair settings that a resumed session lacks, or "".
func (u *upper) missing(r *restart.Record, claudePane pane, claude *panes.Proc) string {
	want := []string{"REX_PAIR=1", "REX_PAIR_SESSION=" + r.Session, "REX_PAIR_PANE=" + r.Pane}
	if r.Greenlight {
		want = append(want, "REX_PAIR_GREENLIGHT=1")
	}
	if r.Lane != nil {
		want = append(want, "REX_PAIR_LANE="+strconv.Itoa(*r.Lane), "REX_PAIR_LANE_REPO="+r.Repo)
	}
	rec := claudePane.record
	if rec == nil || !rec.Trusted || rec.Owner.PID != claude.PID {
		return "Claude's rex-pair settings (Rex has no record of them)"
	}
	for _, entry := range want {
		name, value, _ := strings.Cut(entry, "=")
		if got, ok := panes.Value(rec.Env, name); !ok || !strings.EqualFold(got, value) {
			return "Claude's " + name
		}
	}
	// The review pane is a new shell after a restart: Rex starts it again, not rex-pair's env before it.
	review, err := u.look(r.Pane)
	if err != nil || review.procs.Child == nil {
		return "the review pane's settings (rex couldn't read it)"
	}
	env, known := environOf(review.procs.Child.PID)
	if !known {
		return "the review pane's settings (they can't be read on this machine, and a restart loses them)"
	}
	need := []string{"REX_PAIR_REPO"}
	if r.Lane != nil {
		need = append(need, "REX_PAIR_LANE", "REX_PAIR_LANE_REPO")
	}
	for _, name := range need {
		if value, ok := panes.Value(env, name); !ok || value == "" {
			return "the review pane's " + name
		}
	}
	return ""
}

// laneItem is the item a lane holds in progress, by its lane records, or "".
func (u *upper) laneItem(r *restart.Record) string {
	if r.Lane == nil {
		return ""
	}
	all, err := lanes.NewRecords(u.env).All()
	if err != nil {
		return ""
	}
	name := "lane-" + strconv.Itoa(*r.Lane)
	held := ""
	for _, rec := range all {
		if rec.Lane != nil && *rec.Lane == name && strings.EqualFold(rec.Repo, r.Repo) {
			held = rec.Ref // the newest claim, as All gives the oldest first
		}
	}
	return held
}

// note is what a resumed session is told.
func (u *upper) note(r *restart.Record) string {
	if r.Role == "lane" {
		item := u.laneItem(r)
		if item == "" && r.Item != nil {
			item = *r.Item
		}
		check := "git status, rex-pair status"
		goOn := "then go on from where you were"
		if item != "" {
			check = "git status, hopper brief " + item + ", rex-pair status"
			goOn = "then go on with " + item + " from where you were"
		}
		return "hopper up: this machine restarted and this lane was resumed; nothing that ran before it (reviews, waits) " +
			"is running now. Check your state first (" + check + "), " + goOn + "."
	}
	repo := strings.ToLower(r.Repo)
	status := "hopper train status " + repo
	if train := u.trains[repo]; train != "" {
		status += "; train " + train + " is open"
	}
	return "hopper up: this machine restarted and this session was resumed; nothing that ran before it is running now. " +
		"Check where things stand first (" + status + "), then go on with /hopper:conductor " + repo + "."
}
