package train

import (
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// After a failed train: depart_recover in cmd_depart.sh. Mode check looks at production again and records a
// rollback that worked after all; revert and redeploy reopen the train so that depart finishes it that way.

// refuseRedeploy is refuse_redeploy: refuse a redeploy that the owner must prepare first. They had to start
// departures to ask for it, and the default branch still holds the train, so stop them again: the next train would
// deploy it.
func (d *departure) refuseRedeploy(why, todo string) error {
	stopped := "Departures are stopped again."
	reason := "train " + d.id + " can't be redeployed: " + why
	if d.writeStop(reason) {
		events.Append(d.ctx, d.env, events.Event{Kind: "stopped", Repo: d.repo, Text: "departures stopped for " + d.repo + ": " + reason,
			More: reasonOf("redeploy-refused")})
	} else {
		stopped = "Departures couldn't be stopped; run hopper train stop " + d.repo + " now."
	}
	return d.fail("train " + d.id + " can't be redeployed: " + why + ". Nothing was deployed. " + stopped + " " + todo + ".")
}

func (d *departure) recover(mode string) error {
	st, err := d.state()
	if err != nil {
		return err
	}
	s := jsontext.Child(st, "settings")
	m, before, branch, wt := raw(st.Get("merge")), raw(st.Get("before")), raw(st.Get("default_branch")), raw(st.Get("worktree"))
	url := raw(deployVerify(s).Get("version_url"))
	notify := notifyOf(s)
	if last := d.lastDeparted(); last == nil || raw(last.Get("id")) != d.id {
		return d.fail("a later train of " + d.repo + " has left since train " + d.id + "; it can't be finished any more.")
	}
	if open := d.openTrain(); open != "" {
		return d.fail("train " + open + " of " + d.repo + " is open; depart or abandon it first.")
	}

	// Is the revert merged? GitHub knows better than the state: the owner may have pushed to the revert PR since, or
	// closed it.
	rpr, rm := text(st, "revert_pr"), text(st, "revert_merge")
	// A merge-only train has no production to ask, so a revert noted before is looked up again.
	only := onlyMerges(s)
	if only {
		rm = ""
	}
	if rm == "" {
		found, err := d.findRevertPR(branch)
		if err != nil {
			return err
		}
		if !found {
			return d.fail("can't tell whether train " + d.id + " has a revert PR; try again when GitHub answers.")
		}
		if d.revertPR != nil {
			rpr = jsontext.Text(d.revertPR.Get("number"))
		} else if rpr != "" { // closed without merging: a revert needs a new one
			rpr = ""
			if err := d.edit(func(st *jsontext.Object) {
				st.Delete("revert_pr")
				st.Delete("revert_head")
			}); err != nil {
				return err
			}
		}
	}
	if rpr != "" && rm == "" {
		n, _ := prNumber(rpr)
		answer, err := d.client.PullStateSaying(d.ctx, d.repo, n, d.env.Stderr)
		if err != nil || answer == "" {
			if err := d.alive(); err != nil {
				return err
			}
			return d.fail("can't read the revert PR #" + rpr + "; try again when GitHub answers.")
		}
		if ps := jsontext.ParseObject([]byte(answer)); ps != nil && ps.Get("state") == "MERGED" {
			rm = text(jsontext.Child(ps, "mergeCommit"), "oid")
		}
		if only && rm != "" {
			holds, err := d.revertHolds(st, rm, rpr)
			if err != nil {
				return err
			}
			if !holds {
				rm = ""
			}
		}
	}
	if only && rm == "" {
		if ok, err := d.revertedByOf(st); err != nil {
			return err
		} else if !ok {
			return d.fail("couldn't fetch " + d.repo + "; check your network and try again.")
		}
		rm = d.revertedBy
		if rm != "" && rpr != "" {
			if err := d.dropRevertPR(rpr); err != nil {
				return err
			}
		}
	}
	if mode == "revert" && rm != "" && st.Get("status") == "reverted" {
		return nothing("the revert of train " + d.id + " is already merged.")
	}
	if mode == "redeploy" && rm != "" {
		return d.fail("the revert of train " + d.id + " is merged, so " + branch + " no longer holds it; bring its changes back with new PRs.")
	}
	if mode == "redeploy" && !only {
		g, err := runGate(d.ctx, d.env, d.repo)
		if err != nil {
			if err := d.alive(); err != nil {
				return err
			}
			return d.fail(err.Error())
		}
		if err := d.alive(); err != nil {
			return err
		}
		// As train_gate checked what the gate printed, also for a redeploy.
		if g.board == nil || g.board.ProjectID == "" {
			return d.fail("couldn't read what the gate found for " + d.repo + "; run hopper train check " + d.repo + ".")
		}
		d.board = g.board // as train_gate set PROJECT
		if len(g.hard) > 0 {
			return d.fail("train " + d.id + " can't be redeployed: " + strings.Join(g.hard, "; ") + ".")
		}
		if why := awakeProblem(d.ctx); why != "" {
			return d.fail("train " + d.id + " can't be redeployed: " + why + ".")
		}
		if !d.fetchOrigin(wt) {
			if err := d.alive(); err != nil {
				return err
			}
			return d.fail("couldn't fetch " + d.repo + "; check your network and try again.")
		}
		if !d.isAncestor(wt, m, "refs/remotes/origin/"+branch) {
			return d.fail(branch + " of " + d.repo + " doesn't contain train " + d.id + "'s merge " + short(m) + "; it can't be redeployed.")
		}
	}

	_, pr := releasePR(st)
	if only {
		if mode == "redeploy" {
			return d.fail("train " + d.id + " has nothing to deploy. To keep it, close its revert PR, run hopper shipped ITEM --commit " + short(m) +
				" --merged for each of its items, then hopper train start " + d.repo + ".")
		}
		if mode == "revert" {
			if err := d.refreshCI(branch); err != nil {
				return err
			}
			return d.edit(func(st *jsontext.Object) {
				st.Set("status", "open")
				st.Set("reverting", true)
				if rm == "" {
					st.Delete("revert_merge")
				} else {
					st.Set("revert_merge", rm)
				}
			})
		}
		if rm == "" {
			return d.fail("train " + d.id + " is still revert-failed: " + branch + " still holds it. The owner must act now. " + d.waysOnMerged() + ".")
		}
		if err := d.edit(func(st *jsontext.Object) {
			st.Set("status", "reverted")
			st.Set("revert_merge", rm)
		}); err != nil {
			return err
		}
		d.writeReport()
		d.event(events.Event{Kind: "reverted", Repo: d.repo, Ref: d.repo + "#" + pr,
			Text:  "train " + d.id + " is reverted after all, in " + short(rm) + ". Departures are stopped; the owner runs hopper train start " + d.repo,
			Train: d.id, Notify: notify})
		d.say("train " + d.id + " is reverted, in " + short(rm) + ". The owner runs hopper train start " + d.repo + ".")
		return nil
	}

	// Never over a deploy or rollback that is still going: it would change production afterwards.
	unread := d.fail("can't read " + d.repo + "'s workflow runs, so a deploy may still be going; nothing was changed. Try again.")
	since, ok := fromDate(st.Get("merged_at"))
	if !ok {
		return unread
	}
	runs, err := d.runsSince(branch, since, m)
	if err != nil {
		if err := d.alive(); err != nil {
			return err
		}
		return unread
	}
	var going []string
	for _, r := range deployRuns(runs) {
		if r.Status != "completed" {
			going = append(going, runName(r))
		}
	}
	slices.Sort(going)
	if going = slices.Compact(going); len(going) > 0 {
		return d.fail("a workflow run of " + d.repo + " hasn't finished (" + strings.Join(going, ", ") + "); nothing was changed. Try again when it has.")
	}

	if mode == "redeploy" {
		// Only a change of production proves a run that can't be matched, so it must be off the train.
		command := deployCommand(s)
		off := false
		if commandDispatches(command) && commandWorkflow(d.repo, command, branch) == "" {
			rc, err := d.offCommit(url, m, branch, wt, 4)
			if err != nil {
				return err
			}
			switch rc {
			case 0:
				off = true
			case 1:
				return d.refuseRedeploy("production already shows it, and hopper can't match the runs of its deploy command, so nothing would prove a new deploy",
					"Put production back on "+short(before)+" yourself (run your rollback command, or deploy that commit), then run hopper train start "+d.repo+
						" and this command again. For later trains, let deploy.command name a workflow's .yml file in "+d.repo+", without another --ref or -R")
			default:
				return d.refuseRedeploy("hopper can't tell what production is on from "+url+", and can't match the runs of its deploy command",
					"When the URL answers, run hopper train start "+d.repo+" and this command again")
			}
		}
		// An earlier rollback says nothing about this deploy, so every result starts over.
		if err := d.edit(func(st *jsontext.Object) {
			st.Set("status", "open")
			st.Set("redeploy", true)
			st.Set("redeploy_off", off)
			st.Set("rolled_back", false)
			st.Set("reverting", false)
			st.Set("deployed", false)
			st.Set("verified", false)
			for _, key := range []string{"deploying", "live", "failure", "failure_reason"} {
				st.Delete(key)
			}
			if stops, ok := st.Get("stops").(*jsontext.Object); ok {
				for _, key := range []string{"deploy", "verify", "revert", "finish"} {
					stops.Delete(key)
				}
			}
			st.Delete("failed_at")
			st.Delete("unreturned") // they ship, or another revert returns them
			st.Delete("return_tries")
		}); err != nil {
			return err
		}
		d.say("putting train " + d.id + " back: deploying " + short(m) + " again")
		return nil
	}

	// What is production on?
	good := ""
	for i := int64(1); i <= 4; i++ {
		if d.probeVersion(url, before) {
			good = before
		} else if rm != "" && d.probeLive(url, rm, branch, wt) {
			good = d.liveSHA
		}
		if good != "" || d.versionBody != "" || i == 4 {
			break
		}
		if err := d.sleep(int64(d.pollSeconds()) * i); err != nil {
			return err
		}
	}
	if mode == "revert" {
		return d.edit(func(st *jsontext.Object) {
			st.Set("status", "open")
			st.Set("reverting", true)
			st.Set("rolled_back", good != "")
			if rm != "" {
				st.Set("revert_merge", rm)
			}
		})
	}
	if good == "" {
		why := url + " shows neither " + short(before) + " nor the revert"
		if d.versionBody == "" {
			why = url + " doesn't answer"
		}
		if d.probeVersion(url, m) {
			why = "production is still on the train (" + short(m) + ")"
		}
		return d.fail("train " + d.id + " is still revert-failed: " + why + ". The owner must act now: " + d.waysOn(branch) + ".")
	}
	if err := d.edit(func(st *jsontext.Object) {
		st.Set("status", "reverted")
		st.Set("rolled_back", true)
		if rm != "" {
			st.Set("revert_merge", rm)
		}
	}); err != nil {
		return err
	}
	d.writeReport()
	why := d.waysOn(branch)
	still := ", but " + branch + " still holds the train: revert it or redeploy it"
	if rm != "" {
		why = "the revert PR #" + rpr + " is merged. The owner runs hopper train start " + d.repo
		still = ""
	}
	d.event(events.Event{Kind: "reverted", Repo: d.repo, Ref: d.repo + "#" + pr,
		Text:  "train " + d.id + ": production is back on " + short(good) + " after all" + still + "; see hopper train report " + d.repo + " " + d.id,
		Train: d.id, Notify: notify})
	d.say("train " + d.id + ": production is back on " + short(good) + "; " + why + ".")
	return nil
}

// runName is a run as `.name // .path` named it.
func runName(r gh.WorkflowRun) string {
	if r.Name != "" {
		return r.Name
	}
	return r.Path
}
