package panes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Rex runs a rex command on a block. -s takes a full block ID too, and without it rex looks for -b only
// in the session it runs in.
func Rex(ctx context.Context, limit time.Duration, stderr io.Writer, block string, command []string, args ...string) (string, error) {
	all := append(append(command, "-s", block, "-b", block), args...)
	out, err := proc.Run(ctx, proc.Cmd{Name: "rex", Args: all, Stderr: stderr, Timeout: limit})
	return string(out), err
}

// Problem is why a block couldn't be read.
type Problem struct {
	Text     string // rex's own words, on one line
	NotFound bool   // the block doesn't exist; otherwise rex failed in some other way
}

// Capture returns what is on a block's screen.
func Capture(ctx context.Context, block string, limit time.Duration) (string, *Problem) {
	var stderr strings.Builder
	screen, err := Rex(ctx, limit, &stderr, block, []string{"capture"}, "--trim")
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
	return "", &Problem{Text: run.OneLine(text), NotFound: missing}
}

// ProgramStatus is what the program in a block says it is doing, or "". Records with an id belong to
// other programs (rex-pair).
func ProgramStatus(ctx context.Context, block string, limit time.Duration) string {
	// Only the answer counts. Without one, the rule of two runs decides alone.
	out, _ := Rex(ctx, limit, nil, block, []string{"block", "call"}, "program_status", "{}")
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
			if state := record.Get("state"); jsontext.Given(state) {
				return jsontext.Text(state)
			}
			return ""
		}
	}
	return ""
}

// Busy says whether a program status means working or waiting for an answer.
func Busy(status string) bool {
	switch status {
	case "", "idle", "done", "error", "failed":
		return false
	}
	return true
}
