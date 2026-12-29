package train

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lanes"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// hopper train depart: the only command that merges or deploys. It was cmd_train_depart in lib/hopper/cmd_depart.sh
// (#346), with the same command line, messages, exit codes, events and state files, so a train that the shell
// started is finished here. Up to the merge it is depart.go (#345); after it, a train that deploys is deployed and
// verified (deploy.go, verify.go), a merge-only train's checks on the default branch decide (mergeonly.go), a train
// that fails is rolled back and reverted (revert.go), one that failed can be looked at again, reverted or deployed
// again (recover.go), and one that passed ships (finish.go).

// departure is hopper train depart at work on one train.
type departure struct {
	*trainOps
	id    string
	file  string           // the train's state
	log   string           // its train.log
	wait  clock.Clock      // the shell's time: pathClock, or a test's
	gate  *gate            // what the last gate found
	set   *jsontext.Object // the gate's committed settings (GATE_SETTINGS)
	lock  *trainLock       // nil for a repo without a folder
	busy  *busy
	te    *trainEnv    // the train's environment, from its state's settings
	board *board.Board // the board the gate read, or a newer one (PROJECT)

	// What the shell kept in globals between its functions.
	redeploy       bool   // REDEPLOY: train depart --redeploy reopened the train
	whyFailed      string // WHY_FAILED
	deployOver     bool   // DEPLOY_OVER: the deploy certainly failed
	failedRun      string // FAILED_RUN: the on-merge run that failed
	settleLast     int64  // SETTLE_LAST: the newest workflow run settle_deploy saw
	settleNeed     string // SETTLE_NEED: what proves a redeploy: own, none, change or ""
	settleAfter    int64  // SETTLE_AFTER
	settleStale    bool   // SETTLE_STALE
	settleIdle     bool   // SETTLE_IDLE
	liveSHA        string // LIVE_SHA
	liveSeen       string // LIVE_SEEN
	versionBody    string // VERSION_BODY
	versionMissing bool   // VERSION_MISSING
	deployedSHA    string // DEPLOYED_SHA
	checks         string // CHECKS: green, red or never
	checksFix      string // CHECKS_FIX
	revertedBy     string // REVERTED_BY
	revertPR       *jsontext.Object
	carReopened    bool     // CAR_REOPENED
	leftReopened   []string // LEFT_REOPENED, lowercased items
	cancel         cancelling
	until          int64 // GH_UNTIL: the end of the time that within gives gh calls, 0 outside within
}

const (
	departNeedsTrain = "--%s needs the train: --train ID."
	departOneRecover = "use either --revert or --redeploy."
)

func departCommand(ctx context.Context, args []string, env run.Env) int {
	if !gh.Installed() { // first, as need_basics was
		return env.Fail(run.Error, noGH)
	}
	repo, id, recover := "", "", ""
	for len(args) > 0 {
		switch arg := args[0]; {
		case arg == "--revert" || arg == "--redeploy":
			if recover != "" && recover != arg[2:] {
				return env.Fail(run.Usage, departOneRecover)
			}
			recover, args = arg[2:], args[1:]
		case arg == "--train":
			if len(args) < 2 {
				return env.Fail(run.Usage, "--train needs a train ID.")
			}
			if !trainID.MatchString(args[1]) {
				return env.Fail(run.Usage, "--train takes a train ID like 20261210-1: "+args[1])
			}
			id, args = args[1], args[2:]
		case strings.HasPrefix(arg, "-"):
			return env.Fail(run.Usage, "unknown option for train depart: "+arg)
		default:
			if repo != "" {
				return env.Fail(run.Usage, "train depart takes one owner/repo.")
			}
			repo, args = arg, args[1:]
		}
	}
	repo, code := repoArg(ctx, env, "depart", repo)
	if code != run.OK {
		return code
	}
	if recover != "" && id == "" {
		return env.Fail(run.Usage, fmt.Sprintf(departNeedsTrain, recover))
	}
	ctx, stop := lanes.Guard(ctx)
	defer stop()
	h, err := holdRepo(ctx, env, repo, "depart")
	if err != nil {
		return lanes.Exit(ctx, env, err)
	}
	shellEnv := env
	shellEnv.Clock = pathClock()
	h.client = gh.New(shellEnv) // its retries pause as the shell's did
	d := &departure{trainOps: h.trainOps, lock: h.lock, wait: shellEnv.Clock}
	err = d.depart(id, recover)
	d.end()
	return lanes.Exit(ctx, env, err)
}

// end is train_exit: the busy record goes, then the lock, so that the next holder's busy event comes after our idle
// one.
func (d *departure) end() {
	d.busy.end(context.WithoutCancel(d.ctx))
	d.lock.drop()
}

// at sets the train the departure is about.
func (d *departure) at(id string) {
	d.id = id
	d.file = d.dir + "/runs/" + id + "/state.json"
	d.log = d.dir + "/runs/" + id + "/train.log"
}

// stateOf reads a train's state as state_read did: an error when the file can't be read, and an empty object when
// it isn't one (jq then found nothing in it).
func (d *departure) stateOf(id string) (*jsontext.Object, error) {
	text, err := os.ReadFile(d.dir + "/runs/" + id + "/state.json")
	if err != nil {
		return nil, err
	}
	if st := jsontext.ParseObject(text); st != nil {
		return st, nil
	}
	return &jsontext.Object{}, nil
}

// openTrain is open_train: the ID of the repo's open train, or "".
func (d *departure) openTrain() string {
	for _, id := range trainstate.IDs(d.dir) {
		if st, err := d.stateOf(id); err == nil && st.Get("status") == "open" {
			return id
		}
	}
	return ""
}

// lastDeparted is last_departed: the state of the latest train that left (merged), or nil.
func (d *departure) lastDeparted() *jsontext.Object {
	var last *jsontext.Object
	for _, id := range trainstate.IDs(d.dir) {
		if st, err := d.stateOf(id); err == nil && text(st, "merged_at") != "" {
			last = st
		}
	}
	return last
}

// depart is cmd_train_depart once the arguments are read and the train lock is held.
func (d *departure) depart(id, recover string) error {
	if id != "" {
		if _, err := d.stateOf(id); err != nil {
			return d.fail("no train " + id + " for " + d.repo + ".")
		}
	}
	// An open train goes first: its deploy or rollback doesn't wait for a lane. Cars of a train that is put back ship
	// with it.
	var done, owed string
	if recover != "redeploy" && d.openTrain() == "" {
		var err error
		if done, owed, err = d.returnLeftCars(); err != nil {
			return err
		}
	}
	if id == "" {
		id = d.openTrain()
	}
	if id == "" {
		if last := d.lastDeparted(); last != nil && last.Get("status") == "revert-failed" {
			id = raw(last.Get("id"))
		}
	}
	if done != "" || owed != "" {
		if done != "" {
			done = "back from a reverted train: " + done
		}
		if owed != "" {
			owed = "couldn't send back from a reverted train: " + owed + ". Run hopper train depart " + d.repo + " again in a few minutes"
		}
		status := ""
		if id != "" {
			if st, err := d.stateOf(id); err == nil {
				status = raw(st.Get("status"))
			}
		}
		if recover == "" && (id == "" || status != "revert-failed") {
			if done != "" {
				d.say(done)
			}
			if owed != "" {
				return d.fail(owed + ".")
			}
			return nil
		}
		if done != "" {
			_, _ = fmt.Fprintf(d.env.Stderr, "hopper: %s.\n", done)
		}
		if owed != "" {
			_, _ = fmt.Fprintf(d.env.Stderr, "hopper: %s.\n", owed)
		}
	}
	if id == "" {
		return nothing(d.repo + " has no open train; run hopper train assemble " + d.repo + " first.")
	}
	d.at(id)
	st, err := d.stateOf(id)
	if err != nil {
		return d.fail("no train " + id + " for " + d.repo + ".")
	}
	d.te = newTrainEnv(d.env, jsontext.Child(st, "settings"))
	switch status := raw(st.Get("status")); status {
	case "open":
		if text(st, "unchecked") != "" {
			// A merge-only train whose checks never ran: look again, or revert it as the owner asks.
			if recover == "redeploy" {
				return d.fail("train " + id + " has nothing to deploy; look at its checks again with hopper train depart " + d.repo + ".")
			}
			if err := d.refreshCI(text(st, "default_branch")); err != nil {
				return err
			}
			if recover == "revert" {
				if err := d.edit(func(st *jsontext.Object) {
					st.Set("reverting", true)
					st.Set("failure", "its checks never ran ("+jqString(st.Get("unchecked"))+"), and the owner asked for the revert")
					st.Set("failure_reason", "owner-revert")
					st.Delete("unchecked")
				}); err != nil {
					return err
				}
				recover = ""
			}
			if st, err = d.stateOf(id); err != nil {
				return d.fail("no train " + id + " for " + d.repo + ".")
			}
		}
		if recover != "" {
			return d.fail("train " + id + " is still open; finish it with hopper train depart " + d.repo + ".")
		}
	case "revert-failed":
	case "reverted":
		if recover == "" {
			return nothing("train " + id + " of " + d.repo + " is reverted.")
		}
	default:
		return nothing("train " + id + " of " + d.repo + " is " + status + ".")
	}
	keepAwake(d.ctx)
	d.busy = &busy{env: d.env, repo: d.repo, dir: d.dir, lock: d.lock, doing: "depart"}
	d.busy.say(d.ctx, id, "train "+id+": departing", nil)
	// What a killed depart left: the board of #345's Go part, and the one handed to shipped-car.
	_ = os.Remove(d.dir + "/runs/" + id + "/board.json")
	_ = os.Remove(d.shippedBoard())
	if raw(st.Get("status")) != "open" {
		mode := recover
		if mode == "" {
			mode = "check"
		}
		if err := d.recover(mode); err != nil || recover == "" {
			return err
		}
		if st, err = d.state(); err != nil { // open again
			return err
		}
	} else if merged(st) {
		if why := awakeProblem(d.ctx); why != "" {
			_, _ = fmt.Fprintf(d.env.Stderr, "hopper: %s. Train %s has merged, so depart goes on.\n", why, id)
		}
	}
	if !merged(st) {
		if err := d.toMerge(); err != nil {
			return err
		}
		if d.gate != nil {
			d.board = d.gate.board
		}
	}
	if st, err = d.state(); err != nil {
		return err
	}
	if raw(st.Get("reverting")) == "true" {
		failure := raw(or(st.Get("failure"), "verification failed"))
		return d.revert(failure, raw(or(st.Get("failure_reason"), "")))
	}
	only := onlyMerges(jsontext.Child(st, "settings"))
	if raw(or(st.Get("verified"), false)) == "true" && only {
		if err := d.recheck(); err != nil {
			return err
		}
		if st, err = d.state(); err != nil {
			return err
		}
	}
	if raw(or(st.Get("verified"), false)) != "true" {
		if only {
			err = d.departChecks()
		} else {
			err = d.deployVerify()
		}
		if err != nil {
			return err
		}
	}
	return d.finish()
}

// onlyMerges is merge_only: a train that only merges, and whose checks on the default branch decide.
func onlyMerges(s *jsontext.Object) bool { return jsontext.Child(s, "deploy").Get("none") == true }

// jqString is a value as jq's string interpolation writes it: text as it is, anything else as JSON.
func jqString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsontext.Compact(v)
}

// notifyOf is the settings' notify.push != false, as the events take it.
func notifyOf(s *jsontext.Object) *bool {
	n := jsontext.Child(s, "notify").Get("push") != false
	return &n
}

// ---- the train's log

// appender is a file that each write opens for appending, as >>"$DLOG" did. A file that can't be opened takes
// nothing.
type appender string

func (a appender) Write(p []byte) (int, error) {
	f, err := os.OpenFile(string(a), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	return f.Write(p)
}

// dlog is the train's log, for what the shell sent there.
func (d *departure) dlog() io.Writer { return appender(d.log) }

// logf writes a line to the train's log.
func (d *departure) logf(format string, args ...any) { _, _ = fmt.Fprintf(d.dlog(), format, args...) }

// quietly is the client with gh's words going nowhere (2>/dev/null).
func (d *departure) quietly() *gh.Client { return d.client.WithStderr(io.Discard) }

// ---- keeping the Mac awake

// keepAwake keeps this Mac awake until this process ends (caffeinate -i -s -w PID). It asks uname, as the shell did,
// and not runtime.GOOS: tests have a uname of their own.
func keepAwake(ctx context.Context) {
	name, err := proc.Run(ctx, proc.Cmd{Name: "uname", Args: []string{"-s"}, Timeout: look})
	if err != nil || strings.TrimSpace(string(name)) != "Darwin" || !proc.Find("caffeinate") {
		return
	}
	_ = proc.Start(proc.Cmd{Name: "caffeinate", Args: []string{"-i", "-s", "-w", itoa(os.Getpid())}})
}

// ---- the settings' commands

// commandLimit is how long a command of the settings may run: the shell waited for one however long it took.
const commandLimit = 24 * time.Hour

// runArgv is run_argv: a command's words with {sha} replaced and a leading ~ expanded, in dir, with the train's
// environment and a mark of its own in the train lock (train-exec), all it prints going to the train's log. It
// goes on when depart is stopped, as it did when the shell was killed: its mark then holds the train lock until it
// ends (#106).
func (d *departure) runArgv(dir, sha string, words []string) error {
	if d.lock == nil {
		return d.fail("couldn't run " + strings.Join(words, " ") + ": " + d.repo + " has no train lock.")
	}
	out, err := os.OpenFile(d.log, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return err
	}
	expanded := make([]string, len(words))
	for i, w := range words {
		expanded[i] = expandTilde(d.env, strings.ReplaceAll(w, "{sha}", sha))
	}
	args := []string{"train-exec", d.lock.dir, strconv.Itoa(os.Getpid())}
	for _, folder := range d.te.path {
		args = append(args, "--path", folder)
	}
	for _, v := range slices.DeleteFunc(d.te.vars("", ""), func(v string) bool { return strings.HasPrefix(v, "PATH=") }) {
		args = append(args, "--set", v)
	}
	for _, name := range d.te.unset("", "") {
		args = append(args, "--unset", name)
	}
	done := make(chan error, 1)
	go func() {
		defer func() { _ = out.Close() }()
		// The file itself, not a pipe: the command can go on writing to it when this process is gone.
		_, err := proc.Run(context.WithoutCancel(d.ctx), proc.Cmd{
			Name: "hopper", Self: true, Args: append(append(args, "--"), expanded...), Dir: dir,
			Stdout: out, Stderr: out, Timeout: commandLimit,
		})
		done <- err
	}()
	select {
	case err = <-done:
	case <-d.ctx.Done():
		return d.alive()
	}
	// Its mark is a dead process's now.
	d.lock.clearDead()
	return err
}
