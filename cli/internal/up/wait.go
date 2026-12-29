package up

import (
	"time"

	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// hopper up --wait is what the installed service runs: at boot or login, Rex's server may not have started
// yet, and once it has, it resumes Claude in its panes only after a while. A pane that is still a bare shell
// would look as if Claude didn't come back, and be opened again.

const (
	serverPoll  = 10 * time.Second
	serverLimit = 15 * time.Minute
	settle      = 2 * time.Minute
)

// waitForRex waits until Rex's server answers and has run for settle. It returns the exit code.
func (u *upper) waitForRex() int {
	start := u.env.Clock.Now()
	said := false
	for {
		server, err := panes.RexServer(u.ctx, rexLimit)
		if err == nil {
			return u.settle(server)
		}
		if u.ctx.Err() != nil {
			return run.Error
		}
		if u.env.Clock.Now().Sub(start) >= serverLimit {
			return u.env.Fail(run.Error, "Rex's server didn't start within 15 minutes; start it (rex server start), then run hopper up.")
		}
		if !said {
			u.say("waiting for Rex's server to start.")
			said = true
		}
		if u.env.Clock.Sleep(u.ctx, serverPoll) != nil {
			return run.Error
		}
	}
}

// settle waits until the server has run for 2 minutes, and never longer than that: a clock that was set back
// at boot can put its start ahead of now. A start Rex didn't say counts as now.
func (u *upper) settle(server panes.Server) int {
	now := u.env.Clock.Now()
	started := server.Started
	if started.IsZero() {
		started = now
	}
	wait := min(max(started.Add(settle).Sub(now), 0), settle)
	if wait == 0 {
		return run.OK
	}
	u.say("giving Rex 2 minutes to resume its sessions.")
	if u.env.Clock.Sleep(u.ctx, wait) != nil {
		return run.Error
	}
	return run.OK
}
