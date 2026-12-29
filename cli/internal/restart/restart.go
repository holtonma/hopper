// Package restart keeps a small record of each conductor and lane that runs on this machine, for hopper up:
// which Rex session it is in, how rex-pair opened it, and which Claude conversation it has. A conductor
// records itself with hopper wake register, a lane when it claims an item. hopper up drops a record when Rex
// no longer has its session.
package restart

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/panes"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Record is one session's record. Its file is <state>/restart/<session>.json.
type Record struct {
	Role         string            `json:"role"` // conductor or lane
	Repo         string            `json:"repo"`
	Dir          string            `json:"dir"`     // the folder rex-pair opened
	Session      string            `json:"session"` // the Rex session
	Name         string            `json:"name"`    // its label
	Block        string            `json:"block"`   // Claude's block
	Pane         string            `json:"pane"`    // the review pane's block
	Lane         *int              `json:"lane"`
	Greenlight   bool              `json:"greenlight"`
	Fallback     *string           `json:"fallback"`
	Max          *string           `json:"max"`
	Reviewer     *string           `json:"reviewer"`
	ReviewerEnv  map[string]string `json:"reviewer_env"`
	Model        *string           `json:"model"`
	Effort       *string           `json:"effort"`
	Conversation string            `json:"conversation"`
	Item         *string           `json:"item"`
	PID          *int              `json:"pid"` // Claude's process when this was written
	Recorded     string            `json:"recorded"`
	Pending      bool              `json:"pending,omitempty"` // hopper up ended the session and hasn't opened it again yet
}

// ReviewerSettings are the settings of rex-pair's reviewers that its open passes to the review pane.
var ReviewerSettings = func() []string {
	var names []string
	for _, r := range []string{"AGY", "AGY_CLAUDE", "CODEX", "CLAUDE"} {
		names = append(names, "REX_PAIR_"+r+"_MODEL", "REX_PAIR_"+r+"_EFFORT")
	}
	return names
}()

// rexLimit is how long rex may take to answer while a record is made.
const rexLimit = 10 * time.Second

// Dir is the folder of the records.
func Dir(env run.Env) (string, error) {
	state, err := env.StateDir()
	return filepath.Join(state, "restart"), err
}

func file(dir, session string) string { return filepath.Join(dir, run.PaneName(session)+".json") }

// Save writes a record whole.
func Save(env run.Env, r *Record) error {
	dir, err := Dir(env)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return fmt.Errorf("can't create %s: %w", dir, err)
	}
	text, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return files.Publish(file(dir, r.Session), string(text)+"\n")
}

// Drop removes a session's record. One that isn't there is fine.
func Drop(env run.Env, session string) error {
	dir, err := Dir(env)
	if err != nil {
		return err
	}
	if err := os.Remove(file(dir, session)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// DropBlock removes the records whose Claude is in block.
func DropBlock(env run.Env, block string) error {
	all, _, err := All(env)
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.Block == block {
			if err := Drop(env, r.Session); err != nil {
				return err
			}
		}
	}
	return nil
}

// All returns the records, conductors first, then lanes, each by name, and the files that couldn't be read.
func All(env run.Env) (records []*Record, damaged []string, err error) {
	dir, err := Dir(env)
	if err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("can't read %s: %w", dir, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		text, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // removed just now
		}
		var r Record
		if err != nil || json.Unmarshal(text, &r) != nil || r.Session == "" || file(dir, r.Session) != path ||
			(r.Role != "conductor" && r.Role != "lane") {
			damaged = append(damaged, path)
			continue
		}
		records = append(records, &r)
	}
	slices.SortStableFunc(records, func(a, b *Record) int {
		if a.Role != b.Role {
			return strings.Compare(a.Role, b.Role) // conductor before lane
		}
		return strings.Compare(a.Name, b.Name)
	})
	return records, damaged, nil
}

// FromEnv makes the record of the session it runs in, from the settings that rex-pair gave it, and asks Rex
// for the session's label. It returns nil without a word outside a rex-pair pane, and when block isn't
// this pane's; nil and a note when something it needs is missing.
func FromEnv(ctx context.Context, env run.Env, role, block, repo, item string) (*Record, string) {
	get := env.Getenv
	if get("REX_PAIR") != "1" || block != get("REX_BLOCK") || block == "" {
		return nil, ""
	}
	r := &Record{
		Role: role, Repo: repo, Dir: get("REX_PAIR_REPO"), Session: get("REX_PAIR_SESSION"), Block: block,
		Pane: get("REX_PAIR_PANE"), Greenlight: get("REX_PAIR_GREENLIGHT") == "1", Fallback: given(get("REX_PAIR_FALLBACK")),
		Reviewer: given(get("REX_PAIR_REVIEWER")), Effort: given(get("CLAUDE_EFFORT")),
		Conversation: get("CLAUDE_CODE_SESSION_ID"), Item: given(item), ReviewerEnv: map[string]string{},
		Recorded: env.Clock.Now().UTC().Format(time.RFC3339),
	}
	if r.Greenlight {
		r.Max = given(get("REX_PAIR_GREENLIGHT_MAX"))
	}
	for _, name := range ReviewerSettings {
		if value := get(name); value != "" {
			r.ReviewerEnv[name] = value
		}
	}
	if n, err := strconv.Atoi(get("REX_PAIR_LANE")); err == nil && n > 0 {
		r.Lane = &n
	}
	missing := ""
	switch {
	case r.Session == "":
		missing = "REX_PAIR_SESSION"
	case r.Pane == "":
		missing = "REX_PAIR_PANE"
	case r.Dir == "":
		missing = "REX_PAIR_REPO"
	case r.Conversation == "":
		missing = "CLAUDE_CODE_SESSION_ID"
	case repo == "":
		missing = "the repo on GitHub"
	}
	if missing != "" {
		return nil, fmt.Sprintf("hopper up can't bring this session back after a restart: %s isn't known here.", missing)
	}
	sessions, err := panes.Sessions(ctx, rexLimit)
	if err != nil {
		return nil, fmt.Sprintf("hopper up can't bring this session back after a restart, as rex couldn't name it (%v).", err)
	}
	for _, s := range sessions {
		if s.ID == r.Session {
			r.Name = s.Label
		}
	}
	if r.Name == "" {
		return nil, "hopper up can't bring this session back after a restart, as rex doesn't list " + r.Session + "."
	}
	// Only the model and the pid are read from what Rex would resume; the rest of it can hold secrets.
	record, _ := panes.ResumeRecord(ctx, rexLimit, block) // without one, there is no model to keep
	r.Model = given(record.Flag("--model"))
	r.PID = claudePID(ctx, get("CLAUDE_PID"), record, block)
	return r, ""
}

// claudePID is Claude's process: CLAUDE_PID, else the owner of its resume record, else the block's own
// program when that is Claude. nil when none of them says.
func claudePID(ctx context.Context, set string, record *panes.Resume, block string) *int {
	if n, err := strconv.Atoi(set); err == nil && n > 0 {
		return &n
	}
	if record != nil && record.Program == "claude" && record.Owner.PID > 0 {
		n := record.Owner.PID
		return &n
	}
	if p, err := panes.Process(ctx, rexLimit, block); err == nil && panes.IsClaude(p.Child, record) {
		n := p.Child.PID
		return &n
	}
	return nil
}

func given(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// Note records the session it runs in, and returns a note for stderr when it can't, or "".
func Note(ctx context.Context, env run.Env, role, block, repo, item string) string {
	r, note := FromEnv(ctx, env, role, block, repo, item)
	if r == nil {
		return note
	}
	if err := Save(env, r); err != nil {
		return fmt.Sprintf("hopper up can't bring this session back after a restart: %v.", err)
	}
	return ""
}
