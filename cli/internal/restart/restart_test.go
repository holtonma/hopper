package restart

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// A fake rex: ls prints $HOME/sessions, program_resume_records $HOME/resume, process $HOME/process.
const rex = `#!/bin/sh
[ ! -e "$HOME/fail" ] || { echo "Error: no server" >&2; exit 1; }
case "$1 $7" in
  "ls "*) cat "$HOME/sessions" ;;
  *program_resume_records) cat "$HOME/resume" 2>/dev/null || echo '{"records":[]}' ;;
  *process) cat "$HOME/process" 2>/dev/null || exit 3 ;;
esac`

const records = ".local/state/hopper/restart/"

type box struct {
	t    *testing.T
	home string
	vars map[string]string
}

func newBox(t *testing.T) *box {
	t.Helper()
	home := t.TempDir()
	b := &box{t: t, home: home, vars: map[string]string{
		"HOME": home, "REX_PAIR": "1", "REX_BLOCK": "block:c", "REX_PAIR_SESSION": "session:s", "REX_PAIR_PANE": "block:r",
		"REX_PAIR_REPO": "/git/app", "CLAUDE_CODE_SESSION_ID": "conv", "CLAUDE_PID": "77", "CLAUDE_EFFORT": "high",
		"REX_PAIR_REVIEWER": "agy", "REX_PAIR_AGY_MODEL": "gemini",
	}}
	b.write("bin/rex", rex)
	b.write("sessions", `{"sessions":[{"session_id":"session:s","label":"conductor-app"}]}`)
	t.Setenv("PATH", home+"/bin:/usr/bin:/bin")
	t.Setenv("HOME", home)
	return b
}

func (b *box) write(name, text string) {
	b.t.Helper()
	path := filepath.Join(b.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o777); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) env() run.Env {
	return run.Env{Getenv: func(name string) string { return b.vars[name] }, Stderr: &strings.Builder{}, Clock: clock.Clock{
		Now:   func() time.Time { return time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC) },
		Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}}
}

func TestSaveAllDrop(t *testing.T) {
	b := newBox(t)
	env := b.env()
	if all, damaged, err := All(env); err != nil || all != nil || damaged != nil {
		t.Errorf("nothing yet: %v %v %v", all, damaged, err)
	}
	for _, r := range []Record{
		{Role: "lane", Name: "lane-app-1", Session: "session:l", Block: "block:x"},
		{Role: "conductor", Name: "conductor-b", Session: "session:b", Block: "block:y"},
		{Role: "conductor", Name: "conductor-a", Session: "session:a", Block: "block:x"},
	} {
		if err := Save(env, &r); err != nil {
			t.Fatal(err)
		}
	}
	b.write(records+"bad.json", "{")
	b.write(records+"other.json", `{"role":"lane","session":"session:z"}`)
	b.write(records+"session_q.json", `{"role":"desk","session":"session:q"}`)
	b.write(records+".hidden.json", "{")
	b.write(records+"notes.txt", "x")
	all, damaged, err := All(env)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range all {
		names = append(names, r.Name)
	}
	if strings.Join(names, " ") != "conductor-a conductor-b lane-app-1" || len(damaged) != 3 {
		t.Errorf("all: %v, damaged %v", names, damaged)
	}
	if err := DropBlock(env, "block:x"); err != nil {
		t.Fatal(err)
	}
	if err := Drop(env, "session:none"); err != nil {
		t.Error(err)
	}
	if all, _, _ := All(env); len(all) != 1 || all[0].Name != "conductor-b" {
		t.Errorf("left: %v", all)
	}
	text, err := os.ReadFile(filepath.Join(b.home, records, "session_b.json"))
	if err != nil || !strings.Contains(string(text), "\"role\": \"conductor\",\n  \"repo\": \"\",") || strings.Contains(string(text), "pending") {
		t.Errorf("the file: %s, %v", text, err)
	}
	// Without a home, and with a file where the folder should be.
	b.vars["HOME"] = ""
	if _, _, err := All(b.env()); err == nil {
		t.Error("no state folder is an error")
	}
	if Save(b.env(), &Record{}) == nil || Drop(b.env(), "x") == nil || DropBlock(b.env(), "x") == nil {
		t.Error("no state folder is an error")
	}
	b.vars["HOME"] = b.home + "/file"
	b.write("file/.local/state/hopper", "")
	if Save(b.env(), &Record{Session: "s"}) == nil {
		t.Error("a folder that can't be made is an error")
	}
	if _, _, err := All(b.env()); err == nil {
		t.Error("a folder that can't be read is an error")
	}
}

func TestFromEnv(t *testing.T) {
	b := newBox(t)
	ctx := t.Context()
	r, note := FromEnv(ctx, b.env(), "conductor", "block:c", "o/app", "")
	if r == nil || note != "" {
		t.Fatalf("no record: %s", note)
	}
	if r.Name != "conductor-app" || r.Dir != "/git/app" || r.Pane != "block:r" || *r.PID != 77 || *r.Effort != "high" ||
		*r.Reviewer != "agy" || r.ReviewerEnv["REX_PAIR_AGY_MODEL"] != "gemini" || r.Model != nil || r.Lane != nil ||
		r.Greenlight || r.Max != nil || r.Item != nil || r.Recorded != "2026-12-29T15:00:00Z" || r.Conversation != "conv" {
		t.Errorf("record: %+v", r)
	}
	// A lane, with its model and pid from what Rex would resume.
	b.vars["REX_PAIR_LANE"], b.vars["REX_PAIR_GREENLIGHT"], b.vars["REX_PAIR_GREENLIGHT_MAX"], b.vars["CLAUDE_PID"] = "2", "1", "3", ""
	b.write("resume", `{"records":[{"program":"claude","owner":{"pid":88},"chosen":true,"command":["claude","--model","opus"]}]}`)
	r, _ = FromEnv(ctx, b.env(), "lane", "block:c", "o/app", "o/app#12")
	if r == nil || *r.Lane != 2 || !r.Greenlight || *r.Max != "3" || *r.Model != "opus" || *r.PID != 88 || *r.Item != "o/app#12" {
		t.Errorf("lane: %+v", r)
	}
	// The pid of the block's own Claude.
	b.write("resume", `{"records":[]}`)
	b.write("process", `{"child":{"pid":99,"name":"claude"}}`)
	if r, _ = FromEnv(ctx, b.env(), "lane", "block:c", "o/app", ""); r == nil || *r.PID != 99 {
		t.Errorf("child: %+v", r)
	}
	b.write("process", `{"child":{"pid":99,"name":"zsh"}}`)
	if r, _ = FromEnv(ctx, b.env(), "lane", "block:c", "o/app", ""); r == nil || r.PID != nil {
		t.Errorf("no pid: %+v", r)
	}
	// Silent outside rex-pair, and for another pane.
	if r, note := FromEnv(ctx, b.env(), "lane", "block:other", "o/app", ""); r != nil || note != "" {
		t.Error("another pane is no record")
	}
	b.vars["REX_PAIR"] = ""
	if r, note := FromEnv(ctx, b.env(), "lane", "block:c", "o/app", ""); r != nil || note != "" {
		t.Error("outside rex-pair is no record")
	}
	b.vars["REX_PAIR"] = "1"
	for name, want := range map[string]string{
		"REX_PAIR_SESSION": "REX_PAIR_SESSION isn't known", "REX_PAIR_PANE": "REX_PAIR_PANE isn't", "REX_PAIR_REPO": "REX_PAIR_REPO isn't",
		"CLAUDE_CODE_SESSION_ID": "CLAUDE_CODE_SESSION_ID isn't",
	} {
		before := b.vars[name]
		b.vars[name] = ""
		if r, note := FromEnv(ctx, b.env(), "lane", "block:c", "o/app", ""); r != nil || !strings.Contains(note, want) {
			t.Errorf("without %s: %s", name, note)
		}
		b.vars[name] = before
	}
	if _, note := FromEnv(ctx, b.env(), "lane", "block:c", "", ""); !strings.Contains(note, "the repo on GitHub isn't known") {
		t.Errorf("no repo: %s", note)
	}
	b.write("sessions", `{"sessions":[]}`)
	if _, note := FromEnv(ctx, b.env(), "lane", "block:c", "o/app", ""); !strings.Contains(note, "rex doesn't list session:s") {
		t.Errorf("not listed: %s", note)
	}
	b.write("fail", "")
	if _, note := FromEnv(ctx, b.env(), "lane", "block:c", "o/app", ""); !strings.Contains(note, "rex couldn't name it") {
		t.Errorf("rex fails: %s", note)
	}
}

func TestNote(t *testing.T) {
	b := newBox(t)
	if note := Note(t.Context(), b.env(), "conductor", "block:c", "o/app", ""); note != "" {
		t.Fatal(note)
	}
	if all, _, _ := All(b.env()); len(all) != 1 || all[0].Session != "session:s" {
		t.Errorf("saved: %v", all)
	}
	b.vars["REX_PAIR_SESSION"] = ""
	if note := Note(t.Context(), b.env(), "conductor", "block:c", "o/app", ""); note == "" {
		t.Error("a note for what is missing")
	}
	b.vars["REX_PAIR_SESSION"] = "session:s"
	if err := os.Remove(filepath.Join(b.home, records, "session_s.json")); err != nil {
		t.Fatal(err)
	}
	b.write(records+"session_s.json/x", "")
	if note := Note(t.Context(), b.env(), "conductor", "block:c", "o/app", ""); !strings.Contains(note, "can't bring this session back") {
		t.Errorf("can't save: %q", note)
	}
}
