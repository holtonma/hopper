// Package hopper runs hopper's read-only commands. It is the only package that starts a
// process, and it can start only the commands in this file: each takes fixed arguments, and
// none of them changes the board, the trains or the queue.
package hopper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxOutput  = 8 << 20
	maxMessage = 4 << 10
	// BoardMaxAge is how old, in seconds, the board in a snapshot may be. The snapshot is
	// refreshed at every event, and reading the board costs GitHub API budget that the
	// lanes and conductors share.
	// It is a little under the minute between two polls of an open page: at 60, every other poll
	// would come a second too early and show the board of two minutes ago.
	BoardMaxAge = 55
	// eventsLimit leaves room for a build: after an update, hopper events first builds hopper's Go
	// program, and may download a newer Go for it. Killing that would only start it again.
	// REPORT_LIMIT_MS in reports.js must stay longer than two of these.
	eventsLimit = 5 * time.Minute
)

// command is one allowed way to run hopper.
type command struct {
	args    []string
	timeout time.Duration
	// nothingNew: exit 3 means there was nothing new, or nothing to report, not a failure.
	nothingNew bool
}

// The allowed commands. Add a new read-only one here, and to the test that lists them.

func (c *Client) snapshotCommand() command {
	return command{
		args:    []string{"map", "--json", "--board-max-age", strconv.Itoa(BoardMaxAge)},
		timeout: c.snapshotTimeout,
	}
}

func (c *Client) eventsSinceCommand(line int64) command {
	return command{
		args:       []string{"events", "--json", "--since", strconv.FormatInt(line, 10)},
		timeout:    c.eventsTimeout,
		nothingNew: true,
	}
}

func (c *Client) eventsEndCommand() command {
	return command{args: []string{"events", "--end"}, timeout: c.eventsTimeout}
}

// ReportPeriods is how many periods a report's trend has.
const ReportPeriods = 8

// repoName can't begin with a dash, so it is never an option. An owner can have an underscore: GitHub
// gives one to the accounts that a company manages.
var repoName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*/[A-Za-z0-9._-]+$`)

// ValidRepo says whether a name has the form owner/repo.
func ValidRepo(name string) bool { return repoName.MatchString(name) }

// ReportQuery says which slowdown report to read.
type ReportQuery struct {
	From, To time.Time // days in UTC; To is included
	Repo     string    // empty for all
	Issues   bool      // also ask GitHub for the issues made from a report; needs a repo
}

func (c *Client) reportCommand(q ReportQuery) command {
	args := []string{"report", "slow"}
	if q.Repo != "" {
		args = append(args, q.Repo)
	}
	args = append(args, "--from", q.From.Format(time.DateOnly), "--to", q.To.Format(time.DateOnly),
		"--periods", strconv.Itoa(ReportPeriods), "--json")
	if q.Issues {
		args = append(args, "--issues")
	}
	return command{args: args, timeout: c.eventsTimeout, nothingNew: true}
}

// Client runs the hopper at one path.
type Client struct {
	path            string
	snapshotTimeout time.Duration
	eventsTimeout   time.Duration
}

// New returns a Client for the hopper command at path.
func New(path string) *Client {
	return &Client{path: path, snapshotTimeout: 60 * time.Second, eventsTimeout: eventsLimit}
}

// Events is a part of the events log: End is the log's number of lines.
type Events struct {
	End    int64             `json:"end"`
	Events []json.RawMessage `json:"events"`
}

// Snapshot returns what hopper map --json prints. That command needs hopper's Go program too, and its
// limit, which stops a gh that hangs, is too short for a build. So hopper events, which has the time,
// builds it first when it must be. Only then does a snapshot take longer than that limit.
func (c *Client) Snapshot(ctx context.Context) ([]byte, error) {
	if _, err := c.EventsEnd(ctx); err != nil && ctx.Err() != nil {
		return nil, err
	} // else go on: hopper map says itself what is wrong, and a log that can't be read doesn't matter to it
	return c.run(ctx, c.snapshotCommand())
}

// EventsSince returns the events after the given line of the log.
func (c *Client) EventsSince(ctx context.Context, line int64) (Events, error) {
	var ev Events
	if line < 0 {
		return ev, fmt.Errorf("an events line can't be negative: %d", line)
	}
	out, err := c.run(ctx, c.eventsSinceCommand(line))
	if err != nil {
		return ev, err
	}
	if err := json.Unmarshal(out, &ev); err != nil {
		return Events{}, fmt.Errorf("hopper events printed something that isn't its JSON; run hopper events --json to see it: %w", err)
	}
	return ev, nil
}

// EventsEnd returns the number of lines in the events log.
func (c *Client) EventsEnd(ctx context.Context) (int64, error) {
	out, err := c.run(ctx, c.eventsEndCommand())
	if err != nil {
		return 0, err
	}
	end, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil || end < 0 {
		return 0, errors.New("hopper events --end didn't print a line number; run it to see what it says")
	}
	return end, nil
}

// Report returns what hopper report slow --json prints, also when it has nothing to report.
func (c *Client) Report(ctx context.Context, q ReportQuery) ([]byte, error) {
	if q.Repo != "" && !ValidRepo(q.Repo) {
		return nil, fmt.Errorf("a repo is owner/name, not %q", q.Repo)
	}
	out, err := c.run(ctx, c.reportCommand(q))
	if err != nil {
		return nil, err
	}
	if !json.Valid(out) {
		return nil, errors.New("hopper report slow printed something that isn't JSON; run hopper report slow --json to see it")
	}
	return out, nil
}

// run starts hopper in its own process group and returns what it printed. When ctx ends or
// the time is up, the whole group is killed: hopper is a shell script, and killing only the
// shell would leave the gh it started running.
func (c *Client) run(ctx context.Context, what command) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, what.timeout)
	defer cancel()
	name := "hopper " + what.args[0]
	stdout := &capped{max: maxOutput}
	stderr := &tail{max: maxMessage}
	cmd := exec.CommandContext(ctx, c.path, what.args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	if err == nil {
		return stdout.buf.Bytes(), nil
	}
	if stdout.full {
		return nil, fmt.Errorf("%s printed more than %d MB", name, maxOutput>>20)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return nil, fmt.Errorf("%s didn't finish within %s; check the network and try hopper doctor", name, what.timeout)
	}
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s was stopped: %w", name, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if what.nothingNew && exit.ExitCode() == 3 {
			return stdout.buf.Bytes(), nil
		}
		if line := stderr.lastLine(); line != "" {
			return nil, errors.New(line)
		}
		return nil, fmt.Errorf("%s failed (%w) without saying why; run it to see", name, err)
	}
	return nil, fmt.Errorf("couldn't run %s: %w", name, err)
}

// capped keeps what is written to it, and fails once that is more than max bytes.
type capped struct {
	buf  bytes.Buffer
	max  int
	full bool
}

func (w *capped) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > w.max {
		w.full = true
		return 0, errors.New("too much output")
	}
	return w.buf.Write(p)
}

// tail keeps the last max bytes written to it.
type tail struct {
	buf []byte
	max int
}

func (w *tail) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	if extra := len(w.buf) - w.max; extra > 0 {
		w.buf = append(w.buf[:0], w.buf[extra:]...)
	}
	return len(p), nil
}

func (w *tail) lastLine() string {
	lines := strings.Split(strings.TrimSpace(strings.ToValidUTF8(string(w.buf), "")), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
