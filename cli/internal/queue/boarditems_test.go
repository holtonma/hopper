package queue

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/keptboard"
	"github.com/holtonma/hopper/cli/internal/run"
)

// board-items gives what list --all --json gives, from the board that the map kept, and asks GitHub nothing.
func TestBoardItemsAgreeWithList(t *testing.T) {
	w := newWorld(t)
	code, listed, said := w.run(RunList, "--all", "--json")
	if code != 0 || said != "" {
		t.Fatalf("list: %d %s", code, said)
	}
	none := "hopper: no board is kept yet; hopper map --json reads one\n"
	w.want(RunBoardItems, "", 1, "", none)
	env := run.Env{Getenv: func(name string) string { return w.vars[name] }, Stdout: &strings.Builder{}, Stderr: &strings.Builder{},
		Clock: clock.Clock{Now: func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) }}}
	if _, _, err := keptboard.Load(context.Background(), env, config.Project{Owner: "o", Number: "1"}, 60); err != nil {
		t.Fatal(err)
	}
	w.remove("board") // GitHub can't answer any more
	code, kept, said := w.run(RunBoardItems)
	if code != 0 || said != "" {
		t.Fatalf("board-items: %d %s", code, said)
	}
	var a, b any
	if json.Unmarshal([]byte(listed), &a) != nil || json.Unmarshal([]byte(kept), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("list:\n%s\nboard-items:\n%s", listed, kept)
	}
	if !strings.Contains(kept, `"queue": 1.5`) || !strings.Contains(kept, `"queue": 2,`) {
		t.Errorf("queue places: %s", kept)
	}
	w.want(RunBoardItems, "x", 2, "", "hopper: board-items takes no arguments; it is for hopper board.\n")
	w.write(".config/hopper/config", "owner=o\nproject=x\n")
	if code, _, said := w.run(RunBoardItems); code != 1 || said == "" {
		t.Errorf("a bad project: %d %q", code, said)
	}
	w.write(".config/hopper/config", "owner=o\nproject=1\n")
	delete(w.vars, "HOME")
	if code, _, _ := w.run(RunBoardItems); code != 1 {
		t.Errorf("without HOME: %d", code)
	}
}
