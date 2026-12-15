package wake

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// rexLimit is how long rex may take in wake run and register. With one that hangs, the other panes still
// get their turn.
const rexLimit = 30 * time.Second

// rex runs a rex command on a block. -s takes a full block ID too, and without it rex looks for -b only
// in the session it runs in.
func rex(ctx context.Context, limit time.Duration, stderr io.Writer, block string, command []string, args ...string) (string, error) {
	all := append(append(command, "-s", block, "-b", block), args...)
	out, err := proc.Run(ctx, proc.Cmd{Name: "rex", Args: all, Stderr: stderr, Timeout: limit})
	return string(out), err
}

// rexProblem is why a block couldn't be read.
type rexProblem struct {
	text     string // rex's own words, on one line
	notFound bool   // the block doesn't exist; otherwise rex failed in some other way
}

// capture returns what is on a block's screen.
func capture(ctx context.Context, block string, limit time.Duration) (string, *rexProblem) {
	var stderr strings.Builder
	screen, err := rex(ctx, limit, &stderr, block, []string{"capture"}, "--trim")
	if err == nil {
		return screen, nil
	}
	text := strings.TrimRight(stderr.String(), "\n")
	missing := strings.Contains(text, fmt.Sprintf(`target "%s" not found`, block))
	if text == "" {
		text = "no message"
		if errors.Is(err, proc.ErrTimeout) {
			text = err.Error()
		}
	}
	return "", &rexProblem{text: oneLine(text), notFound: missing}
}

// programStatus is what the program in a block says it is doing, or "". Records with an id belong to
// other programs (rex-pair).
func programStatus(ctx context.Context, block string, limit time.Duration) string {
	// Only the answer counts. Without one, the rule of two runs decides alone.
	out, _ := rex(ctx, limit, nil, block, []string{"block", "call"}, "program_status", "{}")
	v, err := jsontext.NewDecoder([]byte(out)).Next()
	if err != nil {
		return ""
	}
	answer, ok := v.(*jsontext.Object)
	if !ok {
		return ""
	}
	records, _ := answer.Get("records").([]any)
	for _, v := range records {
		record, ok := v.(*jsontext.Object)
		if !ok {
			return ""
		}
		if !record.Has("id") {
			if state := record.Get("state"); given(state) {
				return jsontext.Text(state)
			}
			return ""
		}
	}
	return ""
}

// busy says whether a program status means working or waiting for an answer.
func busy(status string) bool {
	switch status {
	case "", "idle", "done", "error", "failed":
		return false
	}
	return true
}
