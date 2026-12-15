package lock

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
)

// Mark takes a lock in a folder that may hold other files, waiting up to limit: lane_lock_old in
// lib/hopper/cmd_lane.sh. It is for the lane lock's old folder, which a hopper started before the
// lock moved still looks at, and which can also hold a repo's lane records. As in Take, the process
// writes its mark and then looks for others. Only marks are touched: the folder is made when it
// isn't there, and removed on Drop only when it is empty.
func Mark(ctx context.Context, c clock.Clock, dir string, limit time.Duration) (*Lock, error) {
	goroutines(dir).Lock()
	l := &Lock{dir: dir, mark: filepath.Join(dir, "pid."+strconv.Itoa(os.Getpid())), how: "fresh"}
	if err := l.markIn(ctx, c, limit); err != nil {
		goroutines(dir).Unlock()
		return nil, err
	}
	return l, nil
}

func (l *Lock) markIn(ctx context.Context, c clock.Clock, limit time.Duration) error {
	var waited time.Duration
	failed := 0
	for {
		if err := os.MkdirAll(l.dir, 0o777); err != nil {
			failed++
		} else if err := os.WriteFile(l.mark, nil, 0o666); err == nil {
			failed = 0
			who, err := l.others()
			if err != nil {
				return errors.Join(fmt.Errorf("%w: %w", ErrUnwritable, err), l.clear())
			}
			if who != live {
				return nil
			}
			if err := l.clear(); err != nil {
				return fmt.Errorf("%w: %w", ErrUnwritable, err)
			}
		} else if _, statErr := os.Stat(l.dir); statErr == nil {
			failed++
		} // else its holder let go after our MkdirAll, and took the folder with it: try again
		if failed >= maxFailed {
			return fmt.Errorf("%w: %s", ErrUnwritable, l.dir)
		}
		if waited >= limit {
			return ErrHeld
		}
		// Not in step with another that backs off.
		pause := poll + rand.N(4*poll)
		waited += pause
		if err := c.Sleep(ctx, pause); err != nil {
			return err
		}
	}
}
