package panes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
)

// What Rex says about its sessions and the programs in its blocks, for hopper up and the records it reads.

// rexJSON runs rex with these arguments and reads its JSON answer into v.
func rexJSON(ctx context.Context, limit time.Duration, v any, args ...string) error {
	var stderr strings.Builder
	out, err := proc.Run(ctx, proc.Cmd{Name: "rex", Args: args, Stderr: &stderr, Timeout: limit})
	if err != nil {
		return rexFailed(err, stderr.String())
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("rex %s answered with something that isn't its JSON", args[0])
	}
	return nil
}

// rexFailed is the error of a rex that failed, with its own words on one line.
func rexFailed(err error, said string) error {
	said = strings.TrimSpace(said)
	if said == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, oneLine(said))
}

func oneLine(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return text
}

// Session is a Rex session.
type Session struct {
	ID    string `json:"session_id"`
	Label string `json:"label"`
}

// Sessions are Rex's sessions.
func Sessions(ctx context.Context, limit time.Duration) ([]Session, error) {
	var answer struct {
		Sessions *[]Session `json:"sessions"`
	}
	if err := rexJSON(ctx, limit, &answer, "ls", "--json"); err != nil {
		return nil, err
	}
	if answer.Sessions == nil {
		return nil, errors.New("rex ls gave no list of sessions")
	}
	return *answer.Sessions, nil
}

// Blocks are the blocks of a session.
func Blocks(ctx context.Context, limit time.Duration, session string) ([]string, error) {
	var answer struct {
		Blocks *[]struct {
			ID string `json:"block_id"`
		} `json:"blocks"`
	}
	if err := rexJSON(ctx, limit, &answer, "block", "ls", "-s", session, "--short=false", "--json"); err != nil {
		return nil, err
	}
	if answer.Blocks == nil {
		return nil, errors.New("rex block ls gave no list of blocks")
	}
	var ids []string
	for _, b := range *answer.Blocks {
		ids = append(ids, b.ID)
	}
	return ids, nil
}

// Proc is a process in a block, as Rex describes it.
type Proc struct {
	PID   int    `json:"pid"`
	Name  string `json:"name"`
	Argv0 string `json:"argv0"`
	Path  string `json:"path"`
}

// Processes are what runs in a block: Child is the program the block started, Foreground what runs now.
// Either is nil when Rex can't say.
type Processes struct {
	Child      *Proc `json:"child"`
	Foreground *Proc `json:"foreground"`
}

// Process asks Rex what runs in a block.
func Process(ctx context.Context, limit time.Duration, block string) (Processes, error) {
	var answer Processes
	err := rexJSON(ctx, limit, &answer, "block", "call", "-s", block, "-b", block, "process", "{}")
	return answer, err
}

// Resume is a block's chosen record of Rex's Program Resume: what a restart of the block would start again.
// Command and Env can hold secrets: only what a caller names is read from them, and nothing is logged.
type Resume struct {
	Program string `json:"program"`
	Owner   struct {
		PID int `json:"pid"`
	} `json:"owner"`
	Chosen  bool     `json:"chosen"`
	Trusted bool     `json:"trusted"`
	Command []string `json:"command"`
	Env     []string `json:"env"`
}

// ResumeRecord is a block's chosen resume record, or nil when it has none.
func ResumeRecord(ctx context.Context, limit time.Duration, block string) (*Resume, error) {
	var answer struct {
		Records []Resume `json:"records"`
	}
	if err := rexJSON(ctx, limit, &answer, "block", "call", "-s", block, "-b", block, "program_resume_records", "{}"); err != nil {
		return nil, err
	}
	for i := range answer.Records {
		if answer.Records[i].Chosen {
			return &answer.Records[i], nil
		}
	}
	return nil, nil
}

// Value is the value of NAME in a list of NAME=value, and whether it is there.
func Value(env []string, name string) (string, bool) {
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, name+"="); ok {
			return value, true
		}
	}
	return "", false
}

// Flag is the value of a flag in a command (--model X or --model=X), or "".
func (r *Resume) Flag(flag string) string {
	if r == nil {
		return ""
	}
	for i, arg := range r.Command {
		if value, ok := strings.CutPrefix(arg, flag+"="); ok {
			return value
		}
		if arg == flag && i+1 < len(r.Command) {
			return r.Command[i+1]
		}
	}
	return ""
}

// shells are the shells Rex can start a program through: the ones a pane that runs nothing else shows.
var shells = []string{"bash", "zsh", "fish", "nu", "sh", "ash", "dash", "ksh", "mksh", "oksh", "pdksh", "yash"}

// IsShell says whether a process is a shell.
func IsShell(p *Proc) bool {
	if p == nil {
		return false
	}
	for _, name := range []string{p.Name, strings.TrimPrefix(p.Argv0, "-"), filepath.Base(p.Path)} {
		if slices.Contains(shells, filepath.Base(name)) {
			return true
		}
	}
	return false
}

// version is how Claude Code names its process: its version, such as 2.1.332.
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// IsClaude says whether a process is Claude Code: the chosen resume record is Claude's and the process owns
// it, or the process is named claude or by a version.
func IsClaude(p *Proc, record *Resume) bool {
	if p == nil || IsShell(p) {
		return false
	}
	if record != nil && record.Program == "claude" && p.PID > 0 && record.Owner.PID == p.PID {
		return true
	}
	for _, name := range []string{p.Name, filepath.Base(p.Argv0), filepath.Base(p.Path)} {
		if name == "claude" || version.MatchString(name) {
			return true
		}
	}
	return false
}

// AtPrompt says whether the block runs only its shell, which waits at its prompt: the block's own program
// is a shell, nothing else is in the foreground, and no resume record of Claude's is its.
func (p Processes) AtPrompt(record *Resume) bool {
	if !IsShell(p.Child) {
		return false
	}
	if p.Foreground != nil && p.Foreground.PID != p.Child.PID {
		return false
	}
	return record == nil || record.Program != "claude" || record.Owner.PID != p.Child.PID
}

// Claude is the Claude Code process of a block, or nil: in the foreground, or the block's own program.
func (p Processes) Claude(record *Resume) *Proc {
	for _, one := range []*Proc{p.Foreground, p.Child} {
		if IsClaude(one, record) {
			return one
		}
	}
	return nil
}

// Kill ends a session and every program in it.
func Kill(ctx context.Context, limit time.Duration, session string) error {
	var stderr strings.Builder
	if _, err := proc.Run(ctx, proc.Cmd{Name: "rex", Args: []string{"kill", session}, Stderr: &stderr, Timeout: limit}); err != nil {
		return rexFailed(err, stderr.String())
	}
	return nil
}

// HookState is how Rex's hook for Claude Code is installed: current, outdated, missing and so on.
func HookState(ctx context.Context, limit time.Duration) (string, error) {
	var answer struct {
		Harnesses []struct {
			ID    string `json:"id"`
			Items []struct {
				Kind  string `json:"kind"`
				State string `json:"state"`
			} `json:"items"`
		} `json:"harnesses"`
	}
	if err := rexJSON(ctx, limit, &answer, "skill", "status", "--json"); err != nil {
		return "", err
	}
	for _, h := range answer.Harnesses {
		if h.ID != "claude" {
			continue
		}
		for _, item := range h.Items {
			if item.Kind == "hook" {
				return item.State, nil
			}
		}
	}
	return "missing", nil
}

// Send types a line into a block and presses Enter.
func Send(ctx context.Context, limit time.Duration, block, text string) error {
	if _, err := Rex(ctx, limit, nil, block, []string{"send"}, text); err != nil {
		return err
	}
	_, err := Rex(ctx, limit, nil, block, []string{"send-key"}, "enter")
	return err
}

// Server is Rex's server as it says itself.
type Server struct {
	PID     int
	Started time.Time // the zero time when Rex didn't say, or said it in another form
}

// RexServer asks Rex's server how it is, and never starts one: --autostart=false. It fails while no server
// answers.
func RexServer(ctx context.Context, limit time.Duration) (Server, error) {
	var answer struct {
		PID     int    `json:"pid"`
		Started string `json:"started_at"`
	}
	if err := rexJSON(ctx, limit, &answer, "server", "status", "--json", "--autostart=false"); err != nil {
		return Server{}, err
	}
	if answer.PID <= 0 {
		return Server{}, errors.New("rex server status gave no pid")
	}
	s := Server{PID: answer.PID}
	if started, err := time.Parse(time.RFC3339Nano, answer.Started); err == nil {
		s.Started = started
	}
	return s, nil
}
