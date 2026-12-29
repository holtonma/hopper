package gh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// tries is how often a read is sent before it fails. gh_read in lib/hopper/gh.sh has the same rules.
const tries = 3

// ErrUnreachable says that a read couldn't reach GitHub, or got no answer now, at every try. A gh that
// hopper stopped for taking too long isn't tried again: that was a long wait already.
var ErrUnreachable = errors.New("GitHub can't be reached")

var (
	// refused is an answer about the request itself, which would be the same again.
	refused = regexp.MustCompile(`(?i)HTTP 4\d\d|Could not resolve to a`)
	// lost is what gh says when GitHub couldn't be reached, or couldn't answer now.
	lost = regexp.MustCompile(`(?i)HTTP 5\d\d|timeout|timed out|deadline exceeded|connection (reset|refused)|` +
		`connection lost|broken pipe|no such host|name resolution|network is unreachable|no route to host|` +
		`error connecting to|\bEOF\b|something went wrong while executing your query`)
	// seconds is a whole number of at most 4 digits: a longer wait would keep a lane's lock for hours.
	seconds = regexp.MustCompile(`^(0|[1-9]\d{0,3})$`)
)

// unreachable says whether a read that failed with these words of gh can work a moment later.
func unreachable(said string) bool {
	return !refused.MatchString(said) && lost.MatchString(said)
}

// pause is the wait before the second try: $HOPPER_RETRY_SECONDS, or else 2 seconds.
func (c *Client) pause() time.Duration {
	if text := c.env.Getenv("HOPPER_RETRY_SECONDS"); seconds.MatchString(text) {
		if n, err := strconv.Atoi(text); err == nil {
			return time.Duration(n) * time.Second
		}
	}
	return 2 * time.Second
}

// call runs gh for a read, again after a short wait when GitHub couldn't be reached. A write must
// use once: when its answer is lost, nobody knows whether GitHub made the change. Only the last
// try's words go to stderr.
func (c *Client) call(ctx context.Context, limit time.Duration, stderr io.Writer, args ...string) (string, error) {
	return c.retry(ctx, c.once, limit, stderr, args...)
}

// sender is once, quiet, or one like them that sends something on stdin.
type sender func(ctx context.Context, limit time.Duration, stderr io.Writer, args ...string) (string, error)

func (c *Client) retry(ctx context.Context, send sender, limit time.Duration, stderr io.Writer, args ...string) (string, error) {
	for try := 1; ; try++ {
		var said bytes.Buffer
		out, err := send(ctx, limit, &said, args...)
		late := errors.Is(err, proc.ErrTimeout)
		away := err != nil && (late || unreachable(said.String()))
		pause := time.Duration(try) * c.pause()
		timeFor := c.deadline.IsZero() || c.left() > pause // no time for another (gh_within)
		if away && !late && try < tries && timeFor && c.env.Clock.Sleep(ctx, pause) == nil {
			continue
		}
		if stderr != nil {
			// There is nowhere left to say that this failed.
			_, _ = stderr.Write(said.Bytes())
		}
		if away {
			err = fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		return out, err
	}
}
