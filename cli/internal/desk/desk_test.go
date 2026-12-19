package desk

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// box is a home folder that we are in, with fakes for gh, ssh, rex and rex-pair first on PATH.
type box struct {
	t              *testing.T
	home           string
	stdout, stderr strings.Builder
}

const (
	kept      = "state/hopper/"
	claimed   = kept + "lanes/o/app/"
	paneFiles = kept + "wake/"
	fleet     = kept + "trains/"
)

// What the fakes answer is in files: board and comments for gh (with NAME.err it fails), hosts/HOST is a
// script for ssh, panes/BLOCK what a pane is doing, and reviews what rex-pair has.
var fakes = map[string]string{
	"gh": `case "$*" in *--input*) cat >>asked; echo >>asked; answer=comments ;; *) answer=board ;; esac
[ ! -e $answer.err ] || { cat $answer.err >&2; exit 1; }
[ ! -e $answer.note ] || cat $answer.note >&2
cat $answer`,
	"ssh": `while [ "$1" != -- ]; do shift; done
[ -e "hosts/$2" ] || { echo "no such host" >&2; exit 255; }
. "./hosts/$2"`,
	"rex": `for pane; do case "$pane" in block:*) break ;; esac; done
state="$(cat "panes/$pane" 2>/dev/null)" || state=gone
case "$1" in
  capture) [ "$state" != gone ] || { echo "Error: block target \"$pane\" not found" >&2; exit 3; } ;;
  block) echo "{\"records\":[{\"state\":\"$state\"}]}" ;;
esac`,
	"rex-pair": `cat reviews`,
}

// newBox has no other folders on PATH than the system's, so a test never reaches a real rex, rex-pair or gh of ours.
func newBox(t *testing.T) *box {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(home)
	b := &box{t: t, home: home}
	for name, script := range fakes {
		b.write("bin/"+name, "#!/bin/sh\n"+script+"\n")
	}
	for name, value := range map[string]string{
		"HOME": home, "PATH": home + "/bin:/usr/bin:/bin", "XDG_STATE_HOME": home + "/state", "XDG_CONFIG_HOME": "",
		"HOPPER_GH": "", "HOPPER_OWNER": "", "HOPPER_PROJECT": "", "HOPPER_DESK_WAIT": "", "HOPPER_DESK_REX_WAIT": "",
		"GIT_CEILING_DIRECTORIES": filepath.Dir(home), "GIT_CONFIG_GLOBAL": "/dev/null",
	} {
		t.Setenv(name, value)
	}
	b.config()
	b.board(`{"ref":"o/app#1","status":"In Progress"}`)
	b.comments(`[]`)
	return b
}

func (b *box) write(name, text string) {
	b.t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o777); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) remove(names ...string) {
	b.t.Helper()
	for _, name := range names {
		if err := os.RemoveAll(name); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *box) config(lines ...string) {
	b.write(".config/hopper/config", "owner=o\nproject=1\n"+strings.Join(lines, "\n")+"\n")
}

// board is what GitHub has: items as {ref, title, status, queue, labels, blocked_by}. The node ID of o/app#1 is C_o/app#1.
func (b *box) board(items ...string) {
	b.t.Helper()
	nodes := []any{}
	for _, text := range items {
		var item struct {
			Ref, Title, State string
			Status            *string
			Queue             *float64
			Labels, Blocked   []string
			Archived          bool
		}
		if err := json.Unmarshal([]byte(text), &item); err != nil {
			b.t.Fatal(err)
		}
		repo, number, _ := strings.Cut(item.Ref, "#")
		labels, blockers := []any{}, []any{}
		for _, name := range item.Labels {
			labels = append(labels, map[string]any{"name": name})
		}
		for i, ref := range item.Blocked {
			on, _, _ := strings.Cut(ref, "#")
			blockers = append(blockers, map[string]any{"id": ref, "number": i + 1, "state": "OPEN", "repository": map[string]any{"nameWithOwner": on}})
		}
		state := "OPEN"
		if item.State != "" {
			state = item.State
		}
		nodes = append(nodes, map[string]any{
			"id": "I_" + item.Ref, "isArchived": item.Archived, "status": map[string]any{"name": item.Status}, "queue": map[string]any{"number": item.Queue},
			"content": map[string]any{
				"__typename": "Issue", "id": "C_" + item.Ref, "number": json.Number(number), "title": item.Title, "url": "https://x/" + number, "state": state,
				"repository": map[string]any{"nameWithOwner": repo}, "labels": map[string]any{"totalCount": len(labels), "nodes": labels},
				"blockedBy": map[string]any{"nodes": blockers},
			},
		})
	}
	text, err := json.Marshal(map[string]any{"data": map[string]any{"repositoryOwner": map[string]any{"projectV2": map[string]any{
		"id": "P", "fields": map[string]any{"nodes": []any{}}, "items": map[string]any{"pageInfo": map[string]any{"hasNextPage": false}, "nodes": nodes},
	}}}})
	if err != nil {
		b.t.Fatal(err)
	}
	b.write("board", string(text))
}

func (b *box) comments(nodes string) { b.write("comments", `{"data":{"nodes":`+nodes+`}}`) }

func (b *box) claim(number int, more string) {
	b.write(fmt.Sprintf("%s%d.json", claimed, number), fmt.Sprintf(`{"ref":"o/app#%d","claimed_at":"T%d"%s}`, number, number, more))
}

func (b *box) register(name, more string) {
	b.write(paneFiles+"block_"+name+".json", `{"block":"block:`+name+`"`+more+`}`)
}

// enable gives a repo release trains, with the state of each of these (ID, then JSON).
func (b *box) enable(repo string, trains ...string) {
	b.write(fleet+repo+"/enabled", "main\n")
	for i := 0; i < len(trains); i += 2 {
		b.write(fleet+repo+"/runs/"+trains[i]+"/state.json", trains[i+1])
	}
}

// desk runs hopper desk and returns its exit code; what it says is in stdout and stderr.
func (b *box) desk(args ...string) int {
	b.t.Helper()
	b.stdout.Reset()
	b.stderr.Reset()
	return Run(b.t.Context(), args, run.Env{
		Getenv: os.Getenv, Stdout: &b.stdout, Stderr: &b.stderr,
		Clock: clock.Clock{Now: func() time.Time { return time.Date(2026, 12, 19, 11, 2, 3, 0, time.FixedZone("", 3600)) }, Sleep: clock.Real().Sleep},
	})
}

// want runs hopper desk and checks all that it says.
func (b *box) want(code int, stdout, stderr string, args ...string) {
	b.t.Helper()
	if got := b.desk(args...); got != code || b.stdout.String() != stdout || b.stderr.String() != stderr {
		b.t.Errorf("desk %q = %d\n%s%s, want %d\n%s%s", args, got, &b.stdout, &b.stderr, code, stdout, stderr)
	}
}

// json runs hopper desk with --json, which must say nothing on stderr, and returns its answer.
func (b *box) json(command string) *jsontext.Object {
	b.t.Helper()
	code := b.desk(command, "--json")
	o := jsontext.ParseObject([]byte(b.stdout.String()))
	if code != run.OK || b.stderr.String() != "" || o == nil {
		b.t.Fatalf("desk %s = %d\n%s%s", command, code, &b.stdout, &b.stderr)
	}
	return o
}

// at returns what is at a path in a JSON value, such as machines.0.error, as JSON.
func at(v any, path string) string {
	for key := range strings.SplitSeq(path, ".") {
		switch in := v.(type) {
		case *jsontext.Object:
			v = in.Get(key)
		case []any:
			var i int
			if _, err := fmt.Sscan(key, &i); err != nil || i >= len(in) {
				return "nothing"
			}
			v = in[i]
		default:
			return "nothing"
		}
	}
	return jsontext.Compact(v)
}

// has checks what is at each path.
func (b *box) has(v any, want map[string]string) {
	b.t.Helper()
	for path, want := range want {
		if got := at(v, path); got != want {
			b.t.Errorf("%s is %s, want %s", path, got, want)
		}
	}
}

func TestUsage(t *testing.T) {
	b := newBox(t)
	const short = "HOPPER_DESK_REX_WAIT takes whole seconds: 10s\n"
	b.want(run.Usage, "", "hopper: no such desk command: [] (see hopper desk --help)\n")
	b.want(run.Usage, "", "hopper: no such desk command: [\"nope\"] (see hopper desk --help)\n", "nope")
	b.want(run.Usage, "", "hopper: usage: hopper desk brief [--json]\n", "brief", "x")
	b.want(run.Usage, "", "hopper: usage: hopper desk machine --json\n", "machine")
	b.want(run.Usage, "", "hopper: usage: hopper desk cursor [N]\n", "cursor", "1", "2")
	t.Setenv("HOPPER_DESK_REX_WAIT", "10s")
	b.want(run.Usage, "", "hopper: "+short, "brief")
	b.want(run.Error, "", "hopper: "+short, "machine", "--json") // a 2 would mean an old hopper
	t.Setenv("HOPPER_DESK_WAIT", "0")
	b.want(run.Usage, "", "hopper: HOPPER_DESK_WAIT takes whole seconds: 0\n", "brief")
}

func TestNowhereToKeepAnything(t *testing.T) {
	b := newBox(t)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CONFIG_HOME", b.home+"/.config")
	for _, args := range [][]string{{"note", "x"}, {"cursor"}, {"machine", "--json"}} {
		if code := b.desk(args...); code != run.Error || !strings.Contains(b.stderr.String(), "set HOME") {
			t.Errorf("%q = %d, %s", args, code, &b.stderr)
		}
	}
	if code := b.desk("brief"); code != run.OK || !strings.Contains(b.stdout.String(), "(this machine): its state can't be read; ") {
		t.Errorf("brief = %d\n%s%s", code, &b.stdout, &b.stderr)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestAnswerThatCantBePrinted(t *testing.T) {
	b := newBox(t)
	env := run.Env{Getenv: os.Getenv, Stdout: brokenWriter{}, Stderr: &b.stderr, Clock: clock.Real()}
	if code := Run(t.Context(), []string{"machine", "--json"}, env); code != run.Error || !strings.Contains(b.stderr.String(), "can't print the answer: closed.") {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
}

func TestNote(t *testing.T) {
	b := newBox(t)
	b.want(run.OK, "note 1: a b\n", "", "note", "a\nb")
	b.want(run.Nothing, "", "hopper: there is no open note 2; hopper desk brief lists them.\n", "note", "--done", "2")
	b.has(b.json("machine"), map[string]string{"notes": `[{"n":1,"at":"2026-12-19T10:02:03Z","text":"a b"}]`, "notes_error": "null"})
	b.write(kept+"desk/notes.json", "{")
	b.has(b.json("machine"), map[string]string{
		"notes": "[]", "notes_error": `"the notes in ` + b.home + `/state/hopper/desk/notes.json are damaged; fix the file or move it away."`,
	})
}

func TestCursor(t *testing.T) {
	b := newBox(t)
	file := b.home + "/state/hopper/desk/cursor"
	b.want(run.Nothing, "", "hopper: no cursor is saved yet; hopper desk brief says where to go on from.\n", "cursor")
	b.has(b.json("machine"), map[string]string{"cursor": `{"saved":null,"end":0,"from":0}`})
	b.write(kept+"events.jsonl", "{}\n{}\n{}\n")
	b.want(run.OK, "saved: go on from event 2\n", "", "cursor", "2")
	b.want(run.OK, "2\n", "", "cursor")
	b.has(b.json("machine"), map[string]string{"cursor": `{"saved":2,"end":3,"from":2}`})
	b.want(run.Error, "", "hopper: the events log ends at 3, so a cursor of 4 would hide events; save 3 or less.\n", "cursor", "4")
	b.want(run.Usage, "", "hopper: desk cursor takes the end that hopper events printed, a number: 08\n", "cursor", "08")
	b.write(file, "9\n")
	b.has(b.json("machine"), map[string]string{"cursor": `{"saved":9,"end":3,"from":3}`})
	b.write(file, "junk\n")
	b.want(run.Error, "", "hopper: the cursor in "+file+" is damaged; save one with hopper desk cursor N.\n", "cursor")
	const damaged = " is damaged, so go on from event 0, the log's beginning, and save a new one with hopper desk cursor N."
	b.has(b.json("machine"), map[string]string{"cursor": `{"saved":null,"end":3,"from":0,"error":"the saved cursor in ` + file + damaged + `"}`})
	b.remove(kept + "events.jsonl")
	if err := os.Symlink("events.jsonl", kept+"events.jsonl"); err != nil { // a file that nobody can open
		t.Fatal(err)
	}
	const unreadable = "can't read the events log; run hopper events --end on that machine to see why."
	b.has(b.json("machine"), map[string]string{"cursor": `{"saved":null,"end":null,"from":0,"error":"the saved cursor in ` + file + damaged + " Also: " + unreadable + `"}`})
	if code := b.desk("cursor", "0"); code != run.Error || !strings.HasSuffix(b.stderr.String(), "hopper: can't read the end of the events log (see above), so the cursor wasn't saved.\n") {
		t.Errorf("got %d, %s", code, &b.stderr)
	}
	b.remove(kept+"events.jsonl", file)
	b.write(file+"/x", "")
	b.want(run.Error, "", "hopper: can't write "+file+"\n", "cursor", "0")
	b.remove(kept + "desk")
	b.write(kept+"desk", "")
	b.want(run.Error, "", "hopper: can't create "+b.home+"/state/hopper/desk\n", "cursor", "0")
}
