package train

import (
	"strings"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// A train that failed after its merge is rolled back and reverted: depart_revert and what it uses in cmd_depart.sh.

// revertBranch is revert_branch: dir on branch revert/ID, the default branch with the merge reverted, pushed. One
// already on origin is used as it is: an earlier try pushed it, and another couldn't be pushed over it.
func (d *departure) revertBranch(dir, branch, merge string) (bool, error) {
	b := "revert/" + d.id
	if ok, err := d.fetchRetried(dir); err != nil || !ok {
		return false, err
	}
	rc := 0
	for i := 1; i <= 4; i++ {
		rc = exitCode(d.te.origin(d.ctx, dir, d.dlog(), "ls-remote", "--exit-code", "origin", "refs/heads/"+b))
		if err := d.alive(); err != nil {
			return false, err
		}
		if rc == 0 || rc == 2 { // there, or certainly not; anything else is no answer
			break
		}
		if i < 4 {
			if err := d.sleep(int64(d.pollSeconds() * i)); err != nil {
				return false, err
			}
		}
	}
	switch rc {
	case 0:
		ok, err := d.retry(func() bool { return d.te.origin(d.ctx, dir, d.dlog(), "fetch", "-q", "origin", b) == nil })
		if err != nil || !ok {
			return false, err
		}
		return d.te.gitIn(d.ctx, dir, d.dlog(), "switch", "-q", "--discard-changes", "-C", b, "FETCH_HEAD") == nil, d.alive()
	case 2:
		if d.te.gitIn(d.ctx, dir, d.dlog(), "switch", "-q", "--discard-changes", "-C", b, "origin/"+branch) != nil ||
			d.te.gitIn(d.ctx, dir, d.dlog(), "revert", "-m", "1", "--no-edit", merge) != nil {
			return false, d.alive()
		}
		return d.retry(func() bool { return d.te.origin(d.ctx, dir, d.dlog(), "push", "-q", "-u", "origin", b) == nil })
	}
	return false, nil
}

// findRevertPR is find_revert_pr: look on GitHub for the train's revert PR, merged or open. revertPR is it, or nil
// when there is none, and the train's state records it. False when GitHub doesn't answer.
func (d *departure) findRevertPR(branch string) (bool, error) {
	answer, err := d.client.PullForBranch(d.ctx, d.repo, "revert/"+d.id, branch, d.dlog())
	if err != nil {
		d.revertPR = nil
		return false, d.alive()
	}
	d.revertPR = nil
	if answer == "" {
		return true, nil
	}
	p := jsontext.ParseObject([]byte(answer))
	if p == nil {
		return false, nil // jq's --argjson refuses it, and state_edit dies
	}
	d.revertPR = p
	return true, d.edit(func(st *jsontext.Object) {
		st.Set("revert_pr", p.Get("number"))
		st.Set("revert_head", p.Get("headRefOid"))
	})
}

// openRevertPR is open_revert_pr: open the revert PR, unless GitHub has it: the answer to an earlier try may have
// got lost.
func (d *departure) openRevertPR(branch, body string) (bool, error) {
	found, err := d.findRevertPR(branch)
	if err != nil {
		return false, err
	}
	if found && d.revertPR != nil {
		return true, nil
	}
	_ = d.client.CreatePullLogged(d.ctx, d.repo, branch, "revert/"+d.id, "Revert train "+d.id, body, d.dlog())
	if err := d.alive(); err != nil {
		return false, err
	}
	found, err = d.findRevertPR(branch)
	return found && d.revertPR != nil, err
}

// mergeOrMerged is merge_or_merged: merge a PR. A merge whose answer got lost counts.
func (d *departure) mergeOrMerged(pr, head string) bool {
	n, _ := prNumber(pr)
	if d.client.MergePull(d.ctx, d.repo, n, head, d.dlog()) == nil {
		return true
	}
	return d.pullState(pr, d.dlog()) == "MERGED"
}

// mergeCommit is the merge commit of a PR, when it merged (when only), from gh_pull_state with gh's words on the
// user's stderr.
func (d *departure) mergeCommit(pr string, only bool) string {
	oid, _ := d.pullField(pr, d.env.Stderr, func(o *jsontext.Object) any {
		if only && o.Get("state") != "MERGED" {
			return nil
		}
		return jsontext.Child(o, "mergeCommit").Get("oid")
	})
	return oid
}

// rollbackOf is the command that rolls production back, as depart_revert chose it: none for a merge-only train,
// deploy.rollback, or deploy.command when it takes {sha}. A command that jq couldn't look at is no command at all,
// which still waits for the version.
func rollbackOf(s *jsontext.Object) ([]any, bool) {
	deploy := jsontext.Child(s, "deploy")
	if truthy(deploy.Get("none")) {
		return nil, false
	}
	if rb := deploy.Get("rollback"); truthy(rb) {
		return []any{rb}, true
	}
	command, ok := deploy.Get("command").([]any)
	if !ok {
		if o, isObject := deploy.Get("command").(*jsontext.Object); isObject && len(o.Keys()) == 0 {
			return nil, false // any of nothing
		}
		return []any{}, true
	}
	for _, w := range command {
		s, ok := w.(string)
		if !ok {
			return []any{}, true
		}
		if strings.Contains(s, "{sha}") {
			return []any{command}, true
		}
	}
	return nil, false
}

// waysOn is ways_on: the ways on for a train whose revert isn't merged: production is back on the commit before
// it, and the default branch still holds it.
func (d *departure) waysOn(branch string) string {
	return branch + " still holds the train. Revert it: hopper train depart " + d.repo + " --train " + d.id + " --revert. Or put it back: hopper train start " +
		d.repo + ", then hopper train depart " + d.repo + " --train " + d.id + " --redeploy"
}

// waysOnMerged is ways_on_merged: the ways on for a merge-only train that couldn't be reverted.
func (d *departure) waysOnMerged() string {
	return "Fix the revert PR and try again: hopper train depart " + d.repo + " --train " + d.id + " --revert. If you reverted it by hand, record that: hopper train depart " +
		d.repo + " --train " + d.id
}

// revert is depart_revert: roll back, revert, stop departures, send the cars back. It always ends depart, with exit
// code 1. code is why in one word, for the event. It stays in the train's state for a revert that is resumed.
func (d *departure) revert(why, code string) error {
	d.redeploy = false
	st, err := d.state()
	if err != nil {
		return err
	}
	s := jsontext.Child(st, "settings")
	m, before, branch, wt := raw(st.Get("merge")), raw(st.Get("before")), raw(st.Get("default_branch")), raw(st.Get("worktree"))
	notify := notifyOf(s)
	only := onlyMerges(s)
	if err := d.edit(func(st *jsontext.Object) {
		st.Set("reverting", true)
		st.Set("failure", why)
		st.Set("failure_reason", code)
		st.Delete("unchecked")
	}); err != nil {
		return err
	}
	if err := d.statePhase("revert"); err != nil {
		return err
	}
	if !d.writeStop("train " + d.id + " failed: " + why) {
		d.note("couldn't stop " + d.repo + "; run hopper train stop " + d.repo + ".")
	}
	d.event(events.Event{Kind: "stopped", Repo: d.repo, Text: "departures stopped: train " + d.id + " failed: " + why, Train: d.id, Notify: notify,
		More: reasonOf(code)})

	// 1. Roll back to the commit before the train, when the settings say how. A merge-only train has nothing to roll
	// back, but someone may have reverted it already.
	rm := ""
	if only {
		if ok, err := d.revertedByOf(st); err != nil {
			return err
		} else if !ok {
			return d.fail("couldn't fetch " + d.repo + " to revert train " + d.id + "; run hopper train depart " + d.repo + " again to finish the revert.")
		}
		rm = d.revertedBy
		if rm != "" {
			if err := d.edit(func(st *jsontext.Object) { st.Set("revert_merge", rm) }); err != nil {
				return err
			}
			if rpr := text(st, "revert_pr"); rpr != "" {
				if err := d.dropRevertPR(rpr); err != nil {
					return err
				}
			}
		} else if err := d.edit(func(st *jsontext.Object) { st.Delete("revert_merge") }); err != nil { // a revert noted before may be gone again
			return err
		}
		if st, err = d.state(); err != nil {
			return err
		}
	}
	ok := false
	rolledBack := raw(or(st.Get("rolled_back"), false)) == "true"
	if rb, has := rollbackOf(s); !rolledBack && has {
		since := d.now()
		checked, err := d.checkoutSHA(wt, before)
		if err != nil {
			return err
		}
		ran := false
		if checked {
			if ran, err = d.runCommands(wt, rb, before); err != nil {
				return err
			}
		}
		if ran {
			ok, err = d.waitVersion(raw(deployVerify(s).Get("version_url")), before, deployMinutes(s))
		} else {
			// The command failed, but the rollback may be going on without it. The train's own runs count too: one
			// that is still deploying would undo the rollback.
			command := any(nil)
			if len(rb) > 0 {
				command = rb[0]
			}
			ok, err = d.settleDeploy(s, before, m, since, branch, "rollback", command, wt)
		}
		if err != nil {
			return err
		}
		if ok {
			if err := d.edit(func(st *jsontext.Object) { st.Set("rolled_back", true) }); err != nil {
				return err
			}
		}
	} else if rolledBack {
		ok = true
	}

	// 2. A revert PR on the default branch, merged once its CI is green.
	rpr := text(st, "revert_pr")
	if rpr == "" && rm == "" {
		opened, err := d.retry(func() bool {
			found, err := d.findRevertPR(branch)
			return err == nil && found
		})
		if err == nil && opened && d.revertPR == nil {
			after := "deploying"
			if only {
				after = "merging"
			}
			var made bool
			if made, err = d.revertBranch(wt, branch, m); err == nil && made {
				if opened, err = d.retry(func() bool {
					got, err := d.openRevertPR(branch, "Train "+d.id+" failed after "+after+": "+why+". This reverts its merge "+short(m)+".")
					return err == nil && got
				}); err != nil {
					return err
				}
			} else {
				opened = false
			}
		}
		if err := d.alive(); err != nil {
			return err
		}
		if opened && d.revertPR != nil {
			rpr = jsontext.Text(d.revertPR.Get("number"))
		} else {
			d.note("could not open the revert PR for train " + d.id + "; see " + d.log)
		}
	}
	if rpr != "" {
		if st, err = d.state(); err != nil {
			return err
		}
		rm = text(st, "revert_merge")
		again := false
		if rm == "" { // merged before an interruption?
			rm = d.mergeCommit(rpr, true)
			if only && rm != "" {
				holds, err := d.revertHolds(st, rm, rpr)
				if err != nil {
					return err
				}
				if !holds {
					d.note("the revert PR #" + rpr + " was merged in " + short(rm) + ", but " + branch + " holds the train again.")
					rm, again = "", true
				}
			}
			if rm != "" {
				if err := d.edit(func(st *jsontext.Object) { st.Set("revert_merge", rm) }); err != nil {
					return err
				}
			}
		}
		if rm == "" && !again {
			ci := trainCI(st)
			unmerged, err := d.waitCI(rpr, ci, int(minutesOf(ci.Get("timeout_minutes"), 60)), raw(st.Get("revert_head")))
			if err != nil {
				return err
			}
			// CI can take an hour: someone may have reverted the train by now.
			if only {
				if read, err := d.revertedByOf(st); err != nil {
					return err
				} else if !read {
					unmerged = "couldn't fetch " + d.repo + " to see whether the train is still on " + branch
				} else if d.revertedBy != "" {
					rm, unmerged = d.revertedBy, ""
					if err := d.edit(func(st *jsontext.Object) { st.Set("revert_merge", rm) }); err != nil {
						return err
					}
					if err := d.dropRevertPR(rpr); err != nil {
						return err
					}
					now, err := d.state()
					if err != nil {
						return err
					}
					rpr = text(now, "revert_pr")
				}
			}
			switch {
			case unmerged != "" || rm != "":
			default:
				merged, err := d.retry(func() bool { return d.mergeOrMerged(rpr, raw(st.Get("revert_head"))) })
				if err != nil {
					return err
				}
				if !merged {
					unmerged = "GitHub refused the merge (see the train log)"
					break
				}
				rm = d.mergeCommit(rpr, false)
				if rm == "" && only {
					if read, err := d.revertedByOf(st); err != nil {
						return err
					} else if read {
						rm = d.revertedBy
					}
				}
				if rm != "" {
					if err := d.edit(func(st *jsontext.Object) { st.Set("revert_merge", rm) }); err != nil {
						return err
					}
				}
			}
			if unmerged != "" {
				d.note("the revert PR #" + rpr + " wasn't merged: " + unmerged + ".")
			}
		}
	}
	// For a merge-only train, the merged revert is the whole way back.
	if only && rm != "" {
		ok = true
	}
	// With no rollback, production gets back to a good state only by deploying the revert.
	if !ok && rm != "" {
		deployed, err := d.deployCurrent(s, rm, wt, branch)
		if err != nil {
			return err
		}
		if deployed {
			if ok, err = d.waitLive(raw(deployVerify(s).Get("version_url")), rm, deployMinutes(s), branch, wt); err != nil {
				return err
			}
		}
	}

	// 3. The cars go back. The merge closed their issues after the board was read, so read it again (in
	// revert_car): an issue believed open wouldn't be reopened.
	d.board = nil
	how := "reverted in " + short(rm)
	if rpr != "" {
		how = "revert PR #" + rpr + " merged"
	}
	told := ""
	if only {
		told = "was merged, but " + why + ". It is reverted in " + short(rm) + ". The failure may not be this car's fault."
		if rm == "" {
			pr := ""
			if rpr != "" {
				pr = " (PR #" + rpr + ")"
			}
			told = "was merged, but " + why + ". When it failed, its revert" + pr + " wasn't merged yet and needed the owner, so " + branch +
				" still held it. The failure may not be this car's fault."
		}
	}
	if raw(or(st.Get("cars_returned"), false)) != "true" {
		returned, _ := or(st.Get("returned"), []any{}).([]any)
		cars, _ := st.Get("cars").([]any)
		for _, c := range cars {
			car, isCar := c.(*jsontext.Object)
			if !isCar {
				continue
			}
			if containsValue(returned, car.Get("number")) { // not those that went back before
				continue
			}
			if err := d.returnCar(car, told); err != nil {
				return err
			}
		}
		if err := d.edit(func(st *jsontext.Object) {
			unreturned, _ := or(st.Get("unreturned"), []any{}).([]any)
			st.Set("cars_returned", len(unreturned) == 0)
		}); err != nil {
			return err
		}
		if err := d.noteLeftCars(d.id); err != nil {
			return err
		}
	}
	// An event keeps only its first 200 characters, so what to do comes before why.
	text0 := "train " + d.id + " failed (" + why + ")"
	var event string
	prNote := func(format string) string {
		if rpr == "" {
			return ""
		}
		return strings.ReplaceAll(format, "N", rpr)
	}
	switch {
	case only && ok:
		text0 += "; " + how
		event = "train " + d.id + ": " + how + ". Departures are stopped; the owner runs hopper train start " + d.repo + ". It failed: " + why
	case only:
		text0 += " and could NOT be reverted" + prNote(" (revert PR #N)") + ": " + branch + " still holds it"
		event = "train " + d.id + " could NOT be reverted" + prNote(" (PR #N)") + "; " + branch + " still holds it. The owner must act now: hopper train report " +
			d.repo + " " + d.id + ". It failed: " + why
	case ok:
		text0 += " and was rolled back"
		if rm != "" {
			text0 += "; revert PR #" + rpr + " merged"
			event = "train " + d.id + " was rolled back and revert PR #" + rpr + " merged. Departures are stopped; the owner runs hopper train start " + d.repo +
				". It failed: " + why
		} else {
			text0 += "; the revert PR" + prNote(" #N") + " needs the owner (not merged). " + d.waysOn(branch)
			event = "train " + d.id + " was rolled back, but " + branch + " still holds it: revert it or redeploy it, see hopper train report " + d.repo + " " +
				d.id + ". Departures are stopped. It failed: " + why
		}
	default:
		text0 += " and production could NOT be shown back on a good commit" + prNote(" (revert PR #N)")
		event = "train " + d.id + ": production could NOT be shown back on a good commit. The owner must act now. Check again: hopper train depart " + d.repo +
			" --train " + d.id + ". It failed: " + why
	}
	if st, err = d.state(); err != nil {
		return err
	}
	_, pr := releasePR(st)
	at := stamp(d.env)
	status, kind := "reverted", "reverted"
	if !ok {
		status, kind = "revert-failed", "revert-failed"
	}
	if err := d.edit(func(st *jsontext.Object) {
		st.Set("status", status)
		st.Set("reverting", false)
		if !jsontext.Given(st.Get("failed_at")) {
			st.Set("failed_at", at)
		}
	}); err != nil {
		return err
	}
	d.event(events.Event{Kind: kind, Repo: d.repo, Ref: d.repo + "#" + pr, Text: event, Train: d.id, Notify: notify})
	d.writeReport()
	switch {
	case ok:
		return d.fail(text0 + ". Departures for " + d.repo + " are stopped.")
	case only:
		return d.fail(text0 + ". Departures for " + d.repo + " are stopped. " + d.waysOnMerged() + ".")
	}
	return d.fail(text0 + ". Departures for " + d.repo + " are stopped. When nothing is deploying any more, check production again with hopper train depart " +
		d.repo + " --train " + d.id + ".")
}

// containsValue is $list | index($v) != null, for the numbers of a train's state.
func containsValue(list []any, v any) bool {
	for _, x := range list {
		if equal(x, v) {
			return true
		}
	}
	return false
}
