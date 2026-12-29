package up

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/restart"
	"github.com/holtonma/hopper/cli/internal/run"
)

// openArgs are rex-pair's arguments that open a recorded session again. A lane's reviewer and fallback come
// from its repo's settings, and rex-pair names it and sends its prompt; a conductor gets the note as its
// prompt. resume is false for a lane between items, which starts fresh, as its handoff would.
func openArgs(r *restart.Record, note string, resume bool) []string {
	args := []string{"open", r.Dir}
	var claude []string
	if r.Model != nil {
		claude = append(claude, "--model", *r.Model)
	}
	if r.Effort != nil {
		claude = append(claude, "--effort", *r.Effort)
	}
	if r.Lane != nil {
		args = append(args, "--greenlight", "--lane", strconv.Itoa(*r.Lane))
		if resume {
			claude = append(claude, "--resume", r.Conversation)
		}
	} else {
		args = append(args, "--name", r.Name)
		if r.Reviewer != nil {
			args = append(args, "--reviewer", *r.Reviewer)
		}
		if r.Greenlight {
			args = append(args, "--greenlight")
			if r.Fallback != nil {
				args = append(args, "--fallback", *r.Fallback)
			}
			if r.Max != nil {
				args = append(args, "--max", *r.Max)
			}
		}
		claude = append(claude, "--resume", r.Conversation, note)
	}
	if len(claude) > 0 {
		args = append(append(args, "--"), claude...)
	}
	return args
}

// unset are the settings of the session hopper up may run in that rex-pair open must not get: they would
// name that session, its pane or its Claude, and not the one being opened.
func unset() []string {
	names := append([]string{"REX_PAIR", "REX_BLOCK", "REX_SESSION", "CLAUDECODE", "CLAUDE_EFFORT", "CLAUDE_PID"}, proc.HopperOnly...)
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if (strings.HasPrefix(name, "REX_PAIR_") || strings.HasPrefix(name, "CLAUDE_CODE_")) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// shown is an argument list as a shell line, for the summary.
func shown(args []string) string {
	var words []string
	for _, arg := range append([]string{"rex-pair"}, args...) {
		if arg != "" && strings.Trim(arg, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=,@") == "" {
			words = append(words, arg)
		} else {
			words = append(words, "'"+strings.ReplaceAll(arg, "'", `'\''`)+"'")
		}
	}
	return strings.Join(words, " ")
}

// reopen ends a recorded session (unless it is gone already) and opens it again with rex-pair, in its saved
// conversation. It says whether the record is still kept.
func (u *upper) reopen(r *restart.Record, kill bool, why string) bool {
	if info, err := os.Stat(r.Dir); err != nil || !info.IsDir() {
		u.add(leftAlone, r, "%s, but its folder %s is gone", why, r.Dir)
		return true
	}
	item := u.laneItem(r)
	note := u.note(r)
	args := openArgs(r, note, item != "")
	if u.dry {
		u.add(would, r, "%s, so: %s", why, shown(args))
		return true
	}
	r.Pending = true
	if err := restart.Save(u.env, r); err != nil {
		u.add(failed, r, "%s, but its record can't be written (%v), so hopper left it", why, err)
		u.broke = true
		return true
	}
	if kill {
		if err := panes.Kill(u.ctx, rexLimit, r.Session); err != nil {
			r.Pending = false
			if err := restart.Save(u.env, r); err != nil {
				u.env.Note(fmt.Sprintf("can't update the record of %s (%v).", r.Name, err))
			}
			u.add(failed, r, "%s, but rex couldn't end its session (%v)", why, err)
			u.broke = true
			return true
		}
	}
	var env []string
	for _, name := range restart.ReviewerSettings {
		if value, ok := r.ReviewerEnv[name]; ok {
			env = append(env, name+"="+value)
		}
	}
	var stderr strings.Builder
	_, err := proc.Run(u.ctx, proc.Cmd{Name: "rex-pair", Args: args, Env: env, Unset: unset(), Dir: r.Dir, Stderr: &stderr, Timeout: openLimit})
	if err != nil {
		said, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		if said == "" {
			said = err.Error()
		}
		u.add(failed, r, "%s, and rex-pair open failed: %s (hopper up tries again next time)", why, run.OneLine(said))
		u.broke = true
		return true
	}
	u.opened(r, why, item, note)
	return true
}

// opened finds the session rex-pair opened, records it in place of the old one, and watches its Claude start.
func (u *upper) opened(old *restart.Record, why, item, note string) {
	sessions, err := panes.Sessions(u.ctx, rexLimit)
	var found *panes.Session
	for i := range sessions {
		if sessions[i].Label == old.Name && sessions[i].ID != old.Session {
			found = &sessions[i]
		}
	}
	if err != nil || found == nil {
		u.add(back, old, "%s; rex-pair opened it again, but rex doesn't list a session %s: look in Rex", why, old.Name)
		return
	}
	r := *old
	r.Session, r.Pending, r.Recorded, r.PID = found.ID, false, u.now(), nil
	claudeBlock := ""
	var blocks []string
	for i := 0; i < startReads && claudeBlock == ""; i++ {
		if i > 0 && u.env.Clock.Sleep(u.ctx, between) != nil {
			return
		}
		if blocks, err = panes.Blocks(u.ctx, rexLimit, r.Session); err != nil {
			continue
		}
		for _, block := range blocks {
			if p, err := u.look(block); err == nil {
				if claude := p.procs.Claude(p.record); claude != nil {
					claudeBlock, r.PID = block, &claude.PID
				}
			}
		}
	}
	r.Block = claudeBlock
	for _, block := range blocks {
		if block != claudeBlock && claudeBlock != "" {
			r.Pane = block // the review pane: rex-pair opens two
		}
	}
	if err := restart.Save(u.env, &r); err != nil {
		u.env.Note(fmt.Sprintf("can't record the new session of %s (%v).", r.Name, err))
	} else if r.Session != old.Session {
		if err := restart.Drop(u.env, old.Session); err != nil {
			u.env.Note(fmt.Sprintf("can't remove the old record of %s (%v); delete it.", r.Name, err))
		}
	}
	if claudeBlock == "" {
		u.add(waiting, &r, "%s; rex-pair opened it again, but Claude didn't start in it within 3 minutes: look at it", why)
		return
	}
	state, working := u.startedWithin(claudeBlock, startReads)
	switch state {
	case asked:
		u.add(waiting, &r, "%s; opened it again, and a trust or permission question is on its screen: answer it in that pane", why)
		return
	case notYet:
		u.add(waiting, &r, "%s; opened it again, but Claude didn't show its prompt within 3 minutes: look at it", why)
		return
	}
	if r.Lane == nil {
		u.add(back, &r, "%s; opened it again in its conversation, and told it that the machine restarted", why)
		return
	}
	if item == "" {
		u.add(back, &r, "%s; opened it again, fresh: it had no item in progress", why)
		return
	}
	// The lane's prompt comes first; the lane holds an item, so it stops (lane next refuses a second).
	switch u.turnEnded(claudeBlock, working) {
	case asked:
		u.add(waiting, &r, "%s; opened it again, and a trust or permission question is on its screen: answer it in that pane", why)
		return
	case notYet:
		u.add(back, &r, "%s; opened it again, but it wasn't told about the restart; tell it yourself: %s", why, note)
		return
	}
	if err := panes.Send(u.ctx, rexLimit, claudeBlock, note); err != nil {
		u.add(back, &r, "%s; opened it again, but rex couldn't type the note (%v); tell it yourself: %s", why, err, note)
		return
	}
	u.add(back, &r, "%s; opened it again in its conversation, and told it that the machine restarted", why)
}

// turnEnded waits for the lane prompt's turn to start (Claude works, or its screen changes), then to end. begun
// says that Claude was seen working already.
func (u *upper) turnEnded(block string, begun bool) int {
	first, _ := u.capture(block)
	started := begun
	for i := 0; i < startReads && !started; i++ {
		if i > 0 && u.env.Clock.Sleep(u.ctx, between) != nil {
			return notYet
		}
		screen, ok := u.capture(block)
		if ok && isQuestion(screen) {
			return asked
		}
		started = ok && (screen != first || panes.ProgramStatus(u.ctx, block, rexLimit) == "working")
	}
	if !started {
		return notYet
	}
	return u.idleWithin(block, turnReads)
}
