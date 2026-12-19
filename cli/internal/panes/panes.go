// Package panes asks Rex about its blocks, the panes that sessions run in: what is on a screen, what each is
// doing, and which ones are registered for hopper wake.
package panes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// States returns what each of blocks is doing, as {BLOCK: STATE}, or nil without rex. limit is how long rex may
// take for each answer.
func States(ctx context.Context, blocks []string, limit time.Duration) *jsontext.Object {
	if !proc.Find("rex") {
		return nil
	}
	var asking []string
	for _, block := range blocks {
		if block != "" && !slices.Contains(asking, block) {
			asking = append(asking, block)
		}
	}
	// All at once, so that one pane whose rex hangs doesn't hold up the others.
	states := make([]string, len(asking))
	var asked sync.WaitGroup
	for i, block := range asking {
		asked.Go(func() { states[i] = state(ctx, block, limit) })
	}
	asked.Wait()
	answer := &jsontext.Object{}
	for i, block := range asking {
		answer.Set(block, states[i])
	}
	return answer
}

// state is what a pane is doing: working, idle, waiting (at a prompt), gone or unknown.
func state(ctx context.Context, block string, limit time.Duration) string {
	captured, problem := Capture(ctx, block, limit)
	if problem != nil {
		if problem.NotFound {
			return "gone"
		}
		return "unknown"
	}
	status := ProgramStatus(ctx, block, limit)
	switch {
	case status == "working":
		return "working"
	case Busy(status):
		return "waiting"
	case status != "":
		return "idle"
	}
	// No report: what the screen shows.
	scr := ReadScreen(captured)
	switch {
	case scr.Auto:
		return "working"
	case scr.Prompt:
		return "idle"
	}
	return "unknown"
}

// Dir returns the folder with a file for each registered pane.
func Dir(env run.Env) (string, error) {
	state, err := env.StateDir()
	return filepath.Join(state, "wake"), err
}

// File is the file of a block.
func File(dir, block string) string { return filepath.Join(dir, run.PaneName(block)+".json") }

// Files are the files of all registered panes.
func Files(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // no pane was ever registered
	}
	if err != nil {
		return nil, fmt.Errorf("can't read the registered panes (%w); check %s", err, dir)
	}
	var found []string
	for _, entry := range entries {
		file := filepath.Join(dir, entry.Name())
		if strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(file, ".json") {
			continue
		}
		info, err := os.Stat(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) { // one that was removed just now is fine
			return nil, fmt.Errorf("can't read the registered panes (%w); check %s", err, dir)
		}
		if err == nil && info.Mode().IsRegular() {
			found = append(found, file)
		}
	}
	return found, nil
}

// ReadJSON returns the one JSON value in a file.
func ReadJSON(file string) (any, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	values := jsontext.NewDecoder(text)
	v, err := values.Next()
	if err != nil {
		return nil, err
	}
	if _, err := values.Next(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s has more than one value", file)
	}
	return v, nil
}

// Pane is a registered pane.
type Pane struct {
	JSON    any  // what its file has
	Refresh bool // its session waits for a fresh context
}

// Registered returns the registered panes. One whose file can't be read is left out: wake run clears it away.
func Registered(env run.Env) ([]Pane, error) {
	dir, err := Dir(env)
	if err != nil {
		return nil, err
	}
	files, err := Files(dir)
	if err != nil {
		return nil, err
	}
	var all []Pane
	for _, file := range files {
		v, err := ReadJSON(file)
		if err != nil {
			continue
		}
		pane := Pane{JSON: v}
		if o, ok := v.(*jsontext.Object); ok && isFile(env.RefreshFile(jsontext.Text(o.Get("block")))) {
			pane.Refresh = true
			o.Set("refresh", true)
		}
		all = append(all, pane)
	}
	return all, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
