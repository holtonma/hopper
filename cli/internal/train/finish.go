package train

import (
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/events"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// The cars of a train that shipped, and of one that was reverted: depart_finish, revert_car and the cars that are
// owed to their lanes, from cmd_depart.sh.

// shippedBoard is where depart puts the board it read for shipped-car, in the train's folder. A killed depart's is
// removed when the next one starts.
func (d *departure) shippedBoard() string { return d.dir + "/runs/" + d.id + "/shipped-board.json" }

// shipped is train_shipped: hopper shipped for one car, with the board depart read, all it prints and says going to
// the train's log. Its exit code; Ctrl-C stops depart.
func (d *departure) shipped(args ...string) (int, error) {
	if shippedCar == nil {
		return 1, nil
	}
	log, err := os.OpenFile(d.log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return 1, nil
	}
	defer func() { _ = log.Close() }()
	env := d.env
	env.Stdin, env.Stdout, env.Stderr = strings.NewReader(""), log, log
	if d.board != nil {
		file := d.shippedBoard()
		defer func() { _ = os.Remove(file) }()
		text, err := json.Marshal(d.board)
		if err == nil {
			err = os.WriteFile(file, append(text, '\n'), 0o600)
		}
		if err != nil {
			d.note("can't write a temporary file in " + d.dir + "/runs/" + d.id + "; check its space and permissions.")
			return 1, nil
		}
		args = append([]string{"--board", file}, args...)
	}
	code := shippedCar(d.ctx, args, env)
	if code == 130 || code == 143 {
		return code, &lanes.Failure{Code: code}
	}
	return code, d.stopped(nil)
}

// refreshBoard is refresh_project: the board read again, so that shipped-car has the holds made since. The old one
// will do if that fails.
func (d *departure) refreshBoard() {
	env := d.env
	env.Stderr = d.dlog()
	if b, err := loadBoard(d.ctx, env, d.client.WithStderr(d.dlog())); err == nil {
		d.board = b
	}
}

// revertCar is revert_car: after a revert, issue cars go back to Todo for a new PR; PR cars (their PR is merged and
// reverted) are Done, and Dependabot or the owner makes a new one. told is for a merge-only train: one or more
// sentences that start after "Train ID". False when the car didn't go back, for example as another command held the
// lane lock for too long. What fails after the Status is written doesn't count: to do it again could take the item
// from a lane. carReopened is true when a try has reopened the issue and got no further.
func (d *departure) revertCar(train string, car *jsontext.Object, told string) (bool, error) {
	item, pr := raw(car.Get("item")), raw(car.Get("pr"))
	comment := "Train revert: " + train + "\nTrain " + train + " failed its post-deploy checks and was rolled back and reverted. The failure may\n" +
		"not be this car's fault. " + pr + " is merged and reverted, so it can't be reused"
	if told != "" {
		comment = "Train revert: " + train + "\nTrain " + train + " " + told + " " + pr + " is merged, so it can't be reused"
	}
	var args []string
	to, name := "done", "Done"
	if raw(car.Get("kind")) == "issue" {
		comment += ": bring the change back on a new branch from the default branch and open a new PR."
		// A lane can have it again already, after a try that was cut off, or when someone did this by hand.
		args, to, name = []string{"--keep-taken"}, "todo", "Todo"
		if d.carReopened {
			args = append(args, "--reopened")
		}
	} else {
		comment += ". Dependabot or the owner makes a new PR."
	}
	answer, _, err := d.trainOps.board(statusCar, append(args, item, to, "--comment", comment)...)
	if err != nil {
		return false, err
	}
	answer = strings.TrimRight(answer, "\n")
	switch {
	case strings.HasSuffix(answer, "true"):
		return true, nil
	case strings.HasPrefix(answer, "reopened"):
		d.carReopened = true
	}
	d.note("couldn't set " + item + " to " + name + "; hopper train depart " + d.repo + " tries again.")
	return false, nil
}

// uniqueNumbers is jq's unique for a list of numbers.
func uniqueNumbers(list []any) []any {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b any) int {
		x, _ := a.(json.Number).Float64()
		y, _ := b.(json.Number).Float64()
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	return slices.CompactFunc(out, equal)
}

// editTrain is state_edit for another train of the repo.
func (d *departure) editTrain(id string, change func(*jsontext.Object)) error {
	return d.editState(d.dir+"/runs/"+id+"/state.json", change)
}

// markReturned is mark_returned: note in a train's state that car n is back in its lane.
func (d *departure) markReturned(id string, n any) error {
	return d.editTrain(id, func(st *jsontext.Object) {
		returned, _ := or(st.Get("returned"), []any{}).([]any)
		if numbersOnly(returned) {
			st.Set("returned", uniqueNumbers(append(slices.Clone(returned), n)))
		} else {
			st.Set("returned", append(slices.Clone(returned), n))
		}
		st.Set("unreturned", withoutNumber(st, n))
	})
}

// numbersOnly says whether a list has only numbers, which uniqueNumbers sorts.
func numbersOnly(list []any) bool {
	for _, v := range list {
		if _, ok := v.(json.Number); !ok {
			return false
		}
	}
	return true
}

// withoutNumber is [(.unreturned // [])[] | select(.number != $n)].
func withoutNumber(st *jsontext.Object, n any) []any {
	unreturned, _ := or(st.Get("unreturned"), []any{}).([]any)
	return keep(unreturned, func(v any) bool {
		o, ok := v.(*jsontext.Object)
		return !ok || !equal(o.Get("number"), n)
	})
}

// returnCar is return_car: revertCar, and a note of it in the train's state: returned has the numbers of the cars
// that went back, unreturned the ones still owed, as {number, told, reopened}. A car's item also counts as reopened
// when it is in leftReopened, which returnLeftCars sets.
func (d *departure) returnCar(car *jsontext.Object, told string) error {
	return d.returnCarOf(d.id, car, told)
}

func (d *departure) returnCarOf(id string, car *jsontext.Object, told string) error {
	n := car.Get("number")
	d.carReopened = false
	if st, err := d.stateOf(id); err == nil {
		unreturned, _ := or(st.Get("unreturned"), []any{}).([]any)
		d.carReopened = slices.ContainsFunc(unreturned, func(v any) bool {
			o, ok := v.(*jsontext.Object)
			return ok && equal(o.Get("number"), n) && o.Get("reopened") == true
		})
	}
	if slices.Contains(d.leftReopened, jsontext.Lower(raw(car.Get("item")))) {
		d.carReopened = true
	}
	back, err := d.revertCar(id, car, told)
	if err != nil {
		return err
	}
	if back {
		return d.markReturned(id, n)
	}
	reopened := d.carReopened
	return d.editTrain(id, func(st *jsontext.Object) {
		var o jsontext.Object
		o.Set("number", n)
		o.Set("told", told)
		o.Set("reopened", reopened)
		st.Set("unreturned", append(withoutNumber(st, n), &o))
	})
}

// noteLeftCars is note_left_cars: after a revert or a finish that left cars owed, return_tries is {n, at}, the
// tries of returnLeftCars that failed, and when the last try of any kind did. next.go decides by them.
func (d *departure) noteLeftCars(id string) error {
	now := d.now()
	return d.editTrain(id, func(st *jsontext.Object) {
		if unreturned, _ := or(st.Get("unreturned"), []any{}).([]any); len(unreturned) == 0 {
			return
		}
		var tries jsontext.Object
		tries.Set("n", or(jsontext.Child(st, "return_tries").Get("n"), json.Number("0")))
		tries.Set("at", json.Number(itoa64(now)))
		st.Set("return_tries", &tries)
	})
}

// owed says whether a train still owes cars to their lanes.
func owed(st *jsontext.Object) bool {
	unreturned, ok := or(st.Get("unreturned"), []any{}).([]any)
	return !ok || len(unreturned) > 0
}

// trainsWithLeftCars is trains_with_left_cars: the trains of the repo that still owe cars to their lanes, oldest
// first.
func (d *departure) trainsWithLeftCars() []string {
	var ids []string
	for _, id := range trainstate.IDs(d.dir) {
		if st, err := d.stateOf(id); err == nil && owed(st) {
			ids = append(ids, id)
		}
	}
	return ids
}

// allBack is what a train's state gets once it owes no car: no return_tries, and cars_returned true when it was
// false.
func allBack(st *jsontext.Object) {
	st.Delete("return_tries")
	if st.Get("cars_returned") == false {
		st.Set("cars_returned", true)
	}
}

// dropShippedLeftCars is drop_shipped_left_cars: a train that ships an item ends what older trains owe for it: a
// later try would reopen it. items are what this train ships.
func (d *departure) dropShippedLeftCars(items []string) error {
	for _, id := range d.trainsWithLeftCars() {
		if id == d.id {
			continue
		}
		if err := d.editTrain(id, func(st *jsontext.Object) {
			var shipped []any
			cars, _ := st.Get("cars").([]any)
			for _, c := range cars {
				if car, ok := c.(*jsontext.Object); ok && slices.Contains(items, jsontext.Lower(raw(car.Get("item")))) {
					shipped = append(shipped, car.Get("number"))
				}
			}
			unreturned, _ := or(st.Get("unreturned"), []any{}).([]any)
			left := keep(unreturned, func(v any) bool {
				o, ok := v.(*jsontext.Object)
				return !ok || !containsValue(shipped, o.Get("number"))
			})
			st.Set("unreturned", left)
			if len(left) == 0 {
				allBack(st)
			}
		}); err != nil {
			return err
		}
		d.refreshReport(id)
	}
	return nil
}

// returnLeftCars is return_left_cars: send back the cars that earlier tries couldn't. Only items change: nothing is
// deployed, rolled back or merged. It returns what went back and what didn't, as text; both are empty when nothing
// was owed. An item owed by more than one train goes back once (#224): when it went back for one train, the others
// mark it returned, and when its try failed, the others don't try it again in this run. Its reopened flag counts
// for every train.
func (d *departure) returnLeftCars() (string, string, error) {
	var done, owe []string
	d.leftReopened = nil
	defer func() { d.leftReopened = nil }()
	for _, id := range d.trainsWithLeftCars() {
		st, err := d.stateOf(id)
		if err != nil {
			continue
		}
		var reopened []any
		for _, u := range objects(st.Get("unreturned")) {
			if u.Get("reopened") == true {
				reopened = append(reopened, u.Get("number"))
			}
		}
		for _, car := range objects(st.Get("cars")) {
			if containsValue(reopened, car.Get("number")) {
				d.leftReopened = append(d.leftReopened, jsontext.Lower(raw(car.Get("item"))))
			}
		}
	}
	var back, tried []string
	for _, id := range d.trainsWithLeftCars() {
		st, err := d.stateOf(id)
		if err != nil {
			continue
		}
		for _, u := range objects(st.Get("unreturned")) {
			n := u.Get("number")
			car := &jsontext.Object{}
			for _, c := range objects(st.Get("cars")) {
				if equal(c.Get("number"), n) {
					car = c
					break
				}
			}
			item := jsontext.Lower(raw(car.Get("item")))
			switch {
			case slices.Contains(back, item):
				if err := d.markReturned(id, n); err != nil {
					return "", "", err
				}
			case !slices.Contains(tried, item):
				if err := d.returnCarOf(id, car, raw(u.Get("told"))); err != nil {
					return "", "", err
				}
			}
			now, err := d.stateOf(id)
			still := err == nil && slices.ContainsFunc(objects(now.Get("unreturned")), func(o *jsontext.Object) bool { return equal(o.Get("number"), n) })
			if still {
				owe = append(owe, raw(car.Get("item"))+" (train "+id+")")
				if !slices.Contains(tried, item) {
					tried = append(tried, item)
				}
			} else {
				done = append(done, raw(car.Get("item"))+" (train "+id+")")
				if !slices.Contains(back, item) {
					back = append(back, item)
				}
			}
		}
		now := d.now()
		if err := d.editTrain(id, func(st *jsontext.Object) {
			if unreturned, _ := st.Get("unreturned").([]any); len(unreturned) == 0 {
				allBack(st)
				return
			}
			var tries jsontext.Object
			tries.Set("n", addOne(or(jsontext.Child(st, "return_tries").Get("n"), json.Number("0"))))
			tries.Set("at", json.Number(itoa64(now)))
			st.Set("return_tries", &tries)
		}); err != nil {
			return "", "", err
		}
		d.refreshReport(id)
	}
	return strings.Join(done, ", "), strings.Join(owe, ", "), nil
}

// objects are the objects of a list.
func objects(v any) []*jsontext.Object {
	list, _ := v.([]any)
	var out []*jsontext.Object
	for _, x := range list {
		if o, ok := x.(*jsontext.Object); ok {
			out = append(out, o)
		}
	}
	return out
}

// finish is depart_finish: the cars ship, post_deploy runs, the branches go, and the train is shipped.
func (d *departure) finish() error {
	st, err := d.state()
	if err != nil {
		return err
	}
	s := jsontext.Child(st, "settings")
	m, branch, wt := raw(st.Get("merge")), raw(st.Get("default_branch")), raw(st.Get("worktree"))
	notify := notifyOf(s)
	only := onlyMerges(s)
	// Cars that someone took out again by hand aren't on the default branch: they don't ship.
	out, _ := or(st.Get("reverted_cars"), []any{}).([]any)
	isOut := func(car *jsontext.Object) string {
		for _, o := range objects(out) {
			if equal(o.Get("number"), car.Get("number")) {
				return raw(o.Get("by"))
			}
		}
		return ""
	}
	if err := d.statePhase("finish"); err != nil {
		return err
	}
	if raw(or(st.Get("items_shipped"), false)) != "true" {
		// The loaded board can be from before CI and the deploy: read it again, so shipped-car has the holds made
		// since. The old one will do if that fails.
		d.refreshBoard()
		returned, _ := or(st.Get("returned"), []any{}).([]any)
		for _, car := range objects(st.Get("cars")) {
			item := raw(car.Get("item"))
			if by := isOut(car); by != "" {
				// Once: a lane may have it again by now.
				if containsValue(returned, car.Get("number")) {
					continue
				}
				if err := d.returnCar(car, "was merged, and this car was reverted by hand in "+short(by)+"; the rest of the train stays."); err != nil {
					return err
				}
				continue
			}
			args := []string{"--commit", m}
			if only {
				args = append(args, "--merged")
			}
			code, err := d.shipped(append([]string{item}, args...)...)
			if err != nil {
				return err
			}
			if code != 0 {
				d.note("couldn't mark " + item + " shipped; run hopper shipped " + item + " " + strings.Join(args, " ") + ".")
			}
		}
		if err := d.edit(func(st *jsontext.Object) { st.Set("items_shipped", true) }); err != nil {
			return err
		}
		if err := d.noteLeftCars(d.id); err != nil {
			return err
		}
	}
	var items, went, kept []string
	for _, car := range objects(st.Get("cars")) {
		if isOut(car) == "" && !containsOut(out, car) {
			items = append(items, jsontext.Lower(raw(car.Get("item"))))
			went = append(went, raw(car.Get("pr")))
		} else {
			kept = append(kept, raw(car.Get("pr")))
		}
	}
	if err := d.dropShippedLeftCars(items); err != nil {
		return err
	}
	if s.Has("post_deploy") && raw(or(st.Get("post_deployed"), false)) != "true" {
		// From a checkout of the live (or checked) commit, which may be newer than the merge.
		live := raw(or(st.Get("live"), or(st.Get("checked"), st.Get("merge"))))
		ran := false
		checked, err := d.checkoutSHA(wt, live)
		if err != nil {
			return err
		}
		if checked {
			if ran, err = d.runCommands(wt, s.Get("post_deploy"), live); err != nil {
				return err
			}
		}
		if !ran {
			d.event(events.Event{Kind: "post-deploy-failed", Repo: d.repo, Text: "train " + d.id + " shipped, but a post-deploy command failed; see hopper train report " +
				d.repo + " " + d.id, Train: d.id, Notify: notify})
		}
		if err := d.edit(func(st *jsontext.Object) { st.Set("post_deployed", true) }); err != nil {
			return err
		}
	}
	// After a redeploy, the revert PR isn't wanted any more.
	rpr := text(st, "revert_pr")
	if rpr != "" {
		n, _ := prNumber(rpr)
		if d.client.ClosePull(d.ctx, d.repo, n, "Train "+d.id+" was deployed again and shipped, so it isn't reverted.", d.dlog()) != nil {
			d.note("couldn't close the revert PR #" + rpr + "; close it by hand.")
		}
		if err := d.alive(); err != nil {
			return err
		}
	}
	// Branches: the cars' and the release branch on origin (never the default), then local.
	var branches []string
	for _, car := range objects(st.Get("cars")) {
		branches = append(branches, raw(car.Get("head_branch")))
	}
	release := raw(jsontext.Child(st, "release").Get("branch"))
	branches = append(branches, release)
	if rpr != "" {
		branches = append(branches, "revert/"+d.id)
	}
	for _, b := range branches {
		if b != "" && b != branch {
			_ = d.te.origin(d.ctx, wt, d.dlog(), "push", "-q", "origin", "--delete", b)
		}
	}
	if d.te.gitIn(d.ctx, wt, d.dlog(), "checkout", "-q", "--detach", "origin/"+branch) != nil {
		_ = d.te.gitIn(d.ctx, wt, d.dlog(), "checkout", "-q", "--detach")
	}
	_ = d.te.gitIn(d.ctx, wt, d.dlog(), "branch", "-q", "-D", release)
	if err := d.alive(); err != nil {
		return err
	}
	at := stamp(d.env)
	if err := d.edit(func(st *jsontext.Object) {
		st.Set("status", "shipped")
		st.Set("shipped_at", at)
	}); err != nil {
		return err
	}
	d.writeReport()
	how := "train " + d.id + " shipped " + short(m) + ": " + strings.Join(went, ", ")
	if only {
		how = "train " + d.id + " merged in " + short(m) + ", and its checks on " + branch + " are green: " + strings.Join(went, ", ")
	}
	if len(out) > 0 {
		how += ". Reverted by hand, so not shipped: " + strings.Join(kept, ", ")
	}
	_, pr := releasePR(st)
	d.event(events.Event{Kind: "shipped", Repo: d.repo, Ref: d.repo + "#" + pr, Text: how, Train: d.id, Notify: notify})
	if only {
		d.say(how)
	} else {
		d.say("train " + d.id + " shipped: " + strings.Join(went, ", "))
	}
	return nil
}

// containsOut says whether a car is among those out of the default branch, by number.
func containsOut(out []any, car *jsontext.Object) bool {
	return slices.ContainsFunc(objects(out), func(o *jsontext.Object) bool { return equal(o.Get("number"), car.Get("number")) })
}
