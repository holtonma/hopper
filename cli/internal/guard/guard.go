// Package guard is hopper train guard, Claude Code's PreToolUse hook. It reads the hook's JSON on
// stdin and returns 0 to allow or 2, with one sentence on stderr, to block.
//
// In a repo the owner enabled (hopper train enable), nothing may merge, push to the default branch or
// run a deploy command except hopper train depart. Anywhere, nothing may restart departures, touch the
// trains folder or write rex-pair's review records. It stops mistakes and casual workarounds, not a
// session set on getting around it: scripts can, and GitHub's branch protection is the backstop. See
// docs/conductor.md.
//
// It must never fail open. Claude Code goes ahead on every exit code but 2, so whatever goes wrong
// here ends in 2; lib/hopper/guard.sh does the same for what goes wrong outside.
package guard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/run"
)

const sayFailed = "the release-train guard couldn't check this command; ask the owner."

// limit is how long a check may take. Claude Code lets a command through when its hook takes too long:
// the plugin gives it 120 seconds (plugin/hooks/hooks.json), for this and a build (lib/hopper/guard.sh).
const limit = 20 * time.Second

// Run checks the hook call on stdin.
func Run(ctx context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "train guard takes no arguments; it reads the hook's JSON on stdin.")
	}
	why := within(ctx, limit, func(ctx context.Context) string { return decide(ctx, env) })
	if why != "" {
		return env.Fail(run.Usage, why)
	}
	return run.OK
}

// within gives work a time limit, and takes a panic or a late answer for a refusal.
func within(ctx context.Context, limit time.Duration, work func(context.Context) string) string {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	answer := make(chan string, 1)
	go func() {
		why := sayFailed
		defer func() {
			if recover() != nil {
				why = sayFailed
			}
			answer <- why
		}()
		why = work(ctx)
	}()
	select {
	case why := <-answer:
		return why
	case <-ctx.Done():
		return sayFailed
	}
}

// hookCall is what Claude Code sends.
type hookCall struct {
	tool, cwd string
	input     map[string]json.RawMessage
}

func readCall(raw []byte) (hookCall, error) {
	var call hookCall
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return call, err
	}
	if top == nil {
		return call, errors.New("null is no hook call")
	}
	var err error
	if call.tool, err = text(top, "tool_name"); err != nil {
		return call, err
	}
	if call.cwd, err = text(top, "cwd"); err != nil {
		return call, err
	}
	if input, ok := top["tool_input"]; ok {
		err = json.Unmarshal(input, &call.input)
	}
	return call, err
}

// text is a string in a JSON object; "" when it is missing or null.
func text(object map[string]json.RawMessage, name string) (string, error) {
	var value string
	if raw, ok := object[name]; ok {
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", err
		}
	}
	return value, nil
}

// decide returns why the call is refused, or "".
func decide(ctx context.Context, env run.Env) string {
	raw, err := io.ReadAll(env.Stdin)
	if err != nil {
		return sayFailed
	}
	state, err := env.StateDir()
	if err != nil {
		return sayFailed
	}
	// As text, like the registry: filepath.Join takes a .. after a link for another folder.
	where := folders{home: env.Getenv("HOME"), state: strings.TrimSuffix(state, "/hopper"), trains: state + "/trains"}
	reg, err := loadRegistry(where.trains)
	if err != nil {
		return sayFailed
	}
	hook, err := readCall(raw)
	if err != nil {
		if suspect(string(raw), env.Getenv("XDG_STATE_HOME"), reg.blocks) {
			return sayFailed
		}
		return ""
	}
	switch hook.tool {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		return checkFile(hook, where)
	case "Bash":
	default:
		return ""
	}
	command, err := text(hook.input, "command")
	if err != nil {
		return sayFailed
	}
	if hook.cwd == "" {
		if hook.cwd, err = os.Getwd(); err != nil {
			return sayFailed
		}
	}
	c := &checker{
		ctx: ctx, registry: reg, folders: where,
		suspect: suspect(string(raw)+"\n"+command, env.Getenv("XDG_STATE_HOME"), reg.blocks) ||
			len(reg.deploys) > 0 && rerunWords.MatchString(command),
		github: gh.New(env), runs: map[string]string{},
	}
	why := c.check(command, scope{dir: hook.cwd})
	if why == "" && c.failed != nil {
		return sayFailed
	}
	return why
}

// checkFile checks the path that a tool writes to.
func checkFile(hook hookCall, where folders) string {
	name, err := text(hook.input, "file_path")
	if err == nil && name == "" {
		name, err = text(hook.input, "notebook_path")
	}
	if err != nil {
		return sayFailed
	}
	if name == "" {
		return ""
	}
	if !filepath.IsAbs(name) {
		name = hook.cwd + "/" + name
	}
	if where.underTrains(name) {
		return sayTrains
	}
	if underRecords(name) {
		return sayRecords
	}
	return ""
}

var suspectWords = []string{"push", "merge", "deploy", "hopper train", "hopper_", "hopper/trains", "trains/",
	"stop-all", "git/refs", "contents/", "updateref", "createcommitonbranch", "deleteref", "xdg_state_home",
	".local", "rex-pair-reviews", "update-ref", "symbolic-ref"}

// rerunWords are about running a workflow again, which counts only where one deploys.
var rerunWords = regexp.MustCompile(`(?is)\brun\b.*[\s'"]rerun\b|/rerun`)

// suspect says whether a text mentions something the rules are about.
func suspect(text, state string, blocks []string) bool {
	lower := strings.ToLower(text)
	if slices.ContainsFunc(suspectWords, func(w string) bool { return strings.Contains(lower, w) }) {
		return true
	}
	if state != "" && strings.Contains(text, state) {
		return true
	}
	return slices.ContainsFunc(blocks, func(block string) bool {
		escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(block)
		return strings.Contains(text, block) || strings.Contains(text, escaped)
	})
}
