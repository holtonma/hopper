package train

import (
	"regexp"
	"strconv"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
)

// ---- waiting, as the shell counted it

// pollMax is POLL_MAX: more seconds than this for one poll means that the machine slept.
const pollMax = 300

// waiter is wait_start and wait_tick: every wait counts awake time. The time a poll took counts too, since reads
// that are tried again can take minutes, but at most pollMax of it. A pause that took much longer than it should
// means the same (or the clock was set), and then only the pause counts. A poll that got no answer doubles the
// pause, up to 4 times POLL_SECONDS, until one is answered again.
type waiter struct {
	d      *departure
	waited int64 // WAITED
	at     int64 // WAIT_AT
	delay  int64 // WAIT_DELAY
}

func (d *departure) startWait() *waiter {
	return &waiter{d: d, at: d.now(), delay: int64(d.pollSeconds())}
}

// now is the shell's now: date +%s.
func (d *departure) now() int64 { return d.wait.Now().Unix() }

// tick pauses between two polls. It fails only when the departure is cut off.
func (w *waiter) tick(unread bool) error {
	poll := int64(w.d.pollSeconds())
	if !unread {
		w.delay = poll
	}
	t := w.d.now()
	took := t - w.at
	if err := w.d.sleep(w.delay); err != nil {
		return err
	}
	w.at = w.d.now()
	pause := w.at - t
	if took > pollMax {
		w.slept("a check", took, pollMax)
		took = pollMax
	}
	if pause > w.delay+60 {
		w.slept("the pause between two checks", pause, w.delay)
		pause = w.delay
	}
	took = max(took, 0)
	pause = max(pause, w.delay)
	w.waited += took + pause
	if unread && w.delay < poll*4 {
		w.delay *= 2
	}
	return nil
}

// count is wait_count: the time since the last count, for work that was cut off at most seconds: all of it, however
// slow, and at most that, since only a machine that slept can make it longer.
func (w *waiter) count(most int64) {
	t := w.d.now()
	gap := t - w.at
	w.at = t
	w.waited += max(min(gap, most), 0)
}

// answered is wait_answered: the seconds waited up to now, with what this poll has taken so far, for a limit that
// runs from what a poll found out, such as a grace.
func (w *waiter) answered() int64 {
	poll := max(min(w.d.now()-w.at, pollMax), 0)
	return w.waited + poll
}

func (w *waiter) slept(what string, seconds, counted int64) {
	w.d.logf("hopper: %s took %d seconds; this machine probably slept, so only %d of them count\n", what, seconds, counted)
}

// sleep is the shell's sleep N, by its clock. It fails only when the departure is cut off.
func (d *departure) sleep(seconds int64) error {
	if err := d.wait.Sleep(d.ctx, time.Duration(seconds)*time.Second); err != nil {
		return err
	}
	return d.alive()
}

// retry is retry: up to 4 tries of something that needs the network, with growing pauses. It fails only when the
// departure is cut off.
func (d *departure) retry(try func() bool) (bool, error) {
	for i := int64(1); i <= 4; i++ {
		// A signal ends the shell once the command that has it returns, whatever it returned: a try that merged or
		// pushed is no reason to go on.
		ok := try()
		if err := d.alive(); err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
		if i < 4 {
			if err := d.sleep(int64(d.pollSeconds()) * i); err != nil {
				return false, err
			}
		}
	}
	return false, nil
}

// ciLookSeconds is CI_LOOK_SECONDS: the most one look at a commit's CI may take. Tests lower it.
func (d *departure) ciLookSeconds() int64 {
	if n, err := strconv.ParseInt(d.env.Getenv("HOPPER_CI_LOOK_SECONDS"), 10, 64); err == nil {
		return n
	}
	return 120
}

// within is gh_within: the gh calls of what it runs all end within seconds, by the shell's clock. Each gets what is
// left, is killed when that is over, and isn't started when nothing is left.
func (d *departure) within(seconds int64) *gh.Client {
	return d.client.Within(time.Unix(d.now()+seconds, 0))
}

// itoa64 is a number as the shell printed it.
func itoa64(n int64) string { return strconv.FormatInt(n, 10) }

// yamlFile is a workflow file's name.
var yamlFile = regexp.MustCompile(`\.ya?ml$`)
