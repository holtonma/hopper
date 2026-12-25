package train

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Merging a car into the release branch, and the repo's merge rules (trains.merge_rules in .hopper/conductor.json):
// files a repo says can be merged without judgment when git finds a conflict in them. A rule takes only the
// conflicts it is sure of; with any other, the car goes back to its lane as without rules.

// plumb is a gitFn in the train's environment: git's answer as it is, nothing of what it says.
func (e *trainEnv) plumb(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	var out bytes.Buffer
	_, err := proc.Run(ctx, proc.Cmd{
		Name: "git", Args: append([]string{"-C", dir}, args...), Env: e.vars("", ""), Unset: e.unset("", ""),
		Stdin: strings.NewReader(stdin), Stdout: &out, Timeout: time.Minute,
	})
	return out.String(), err
}

// merge is what a merge of a car left: the files it merged by rule, or, when it failed, the paths that conflicted
// before the rules took any.
type merge struct {
	ok       bool
	byRule   []any    // [{path, rule}]
	conflict []string // the paths, as git gave them
}

// paths is CONFLICT_PATHS: the conflicting paths for a message, cut short.
func (m merge) paths() string {
	clean := make([]string, len(m.conflict))
	for i, path := range m.conflict {
		clean[i] = controls.ReplaceAllString(path, "?")
	}
	return strings.Join(brief(clean), ", ")
}

// controls are the characters that jq's [[:cntrl:]] matches.
var controls = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// brief is JQ_BRIEF: the first 5 texts, each at most 200 characters, and how many more there are.
func brief(texts []string) []string {
	var out []string
	for i, text := range texts {
		if i == 5 {
			out = append(out, "and "+itoa(len(texts)-5)+" more")
			break
		}
		if r := []rune(text); len(r) > 200 {
			text = string(r[:200]) + "..."
		}
		out = append(out, text)
	}
	return out
}

// byRuleText is JQ_BY_RULE: the files of a car that were merged by rule, as text; the names are JSON.
func byRuleText(byRule []any) string {
	var parts []string
	for _, v := range byRule {
		o, _ := v.(*jsontext.Object)
		if o == nil {
			continue
		}
		parts = append(parts, jsontext.Compact(o.Get("path"))+" ("+jsontext.Text(o.Get("rule"))+")")
	}
	return strings.Join(parts, ", ")
}

// mergeCar merges head into dir's current branch. On a conflict it finishes it by the rules, or else undoes it.
func (a *assembly) mergeCar(ctx context.Context, dir, head, message string, rules map[string]string) merge {
	args := []string{"merge", "-q", "--no-ff", "--no-edit", "-m", message, head}
	if len(rules) > 0 {
		args = append([]string{"-c", "rerere.enabled=false"}, args...) // no remembered resolution beside the rules
	}
	if a.te.gitIn(ctx, dir, a.log, args...) == nil {
		return merge{ok: true, byRule: []any{}}
	}
	// Before the rules resolve any of them.
	var conflict []string
	if out, err := a.te.gitAnswer(ctx, dir, nil, "diff", "--name-only", "--diff-filter=U", "-z"); err == nil || out != "" {
		for _, path := range strings.Split(out, "\x00") {
			if path != "" {
				conflict = append(conflict, path)
			}
		}
	}
	if byRule, ok := a.finishByRule(ctx, dir, rules, message); ok {
		return merge{ok: true, byRule: byRule}
	}
	if a.te.gitIn(ctx, dir, nil, "merge", "--abort") != nil {
		_ = a.te.gitIn(ctx, dir, nil, "reset", "-q", "--hard")
	}
	return merge{conflict: conflict, byRule: []any{}}
}

// finishByRule finishes the merge that dir stopped in, by rule, and commits it. On failure the merge is still
// unfinished: the caller aborts it.
func (a *assembly) finishByRule(ctx context.Context, dir string, rules map[string]string, message string) ([]any, bool) {
	merged, tree, ok := byRules(ctx, a.te.plumb, dir, "HEAD", "MERGE_HEAD", rules)
	if !ok {
		return nil, false
	}
	// The merge stopped at exactly those conflicts.
	index, err := a.te.gitAnswer(ctx, dir, a.log, "ls-files", "-u", "-z")
	if err != nil {
		return nil, false
	}
	parts := strings.Split(tree, "\x00")
	end := slices.Index(parts, "")
	listed := strings.Split(index, "\x00")
	if end < 1 || !slices.Equal(parts[1:end], listed[:len(listed)-1]) {
		return nil, false
	}
	byRule := []any{}
	var named []string
	for _, f := range merged {
		// Through the index, so nothing is ever written through a symlink.
		oid, err := a.te.plumb(ctx, dir, f.text, "hash-object", "-w", "--no-filters", "--stdin")
		if err != nil {
			return nil, false
		}
		if a.te.gitIn(ctx, dir, a.log, "update-index", "--cacheinfo", f.mode+","+strings.TrimSpace(oid)+","+f.path) != nil ||
			a.te.gitIn(ctx, dir, a.log, "checkout-index", "-f", "--", f.path) != nil {
			return nil, false
		}
		var o jsontext.Object
		o.Set("path", f.path)
		o.Set("rule", f.rule)
		byRule = append(byRule, &o)
		named = append(named, f.path+" ("+f.rule+")")
	}
	if left, err := a.te.gitAnswer(ctx, dir, a.log, "ls-files", "-u"); err != nil || left != "" {
		return nil, false
	}
	// Without the pre-commit and commit-msg hooks: one that edits files or the message would change what the rules
	// made. A clean merge runs pre-merge-commit and commit-msg instead, and the repo's tests run on both.
	if a.te.gitIn(ctx, dir, a.log, "commit", "-q", "--no-verify", "-m", message, "-m", "Merged by rule: "+strings.Join(named, ", ")) != nil {
		return nil, false
	}
	return byRule, true
}

// conflictsAlone says whether head conflicts with base, the default branch's commit, on its own; it is tried away
// from the train's branch, which is checked out again afterwards. The merge it tried is the last one.
func (a *assembly) conflictsAlone(ctx context.Context, head string) (merge, error) {
	if a.te.gitIn(ctx, a.wt, a.log, "switch", "-q", "--discard-changes", "--detach", a.base) != nil {
		return merge{}, a.fail("couldn't check out " + a.base + " in " + a.wt + "; see " + a.logPath + ".")
	}
	m := a.mergeCar(ctx, a.wt, head, "Trial merge", a.rules)
	if a.te.gitIn(ctx, a.wt, a.log, "switch", "-q", "--discard-changes", a.branch) != nil {
		return merge{}, a.fail("couldn't go back to " + a.branch + " in " + a.wt + "; see " + a.logPath + ".")
	}
	return m, nil
}

// RunRulesFinish is train-rules-finish DIR RULES MESSAGE: it finishes the merge that DIR stopped in by the rules
// (JSON), commits it with MESSAGE and prints the files it merged by rule, or exits 1 and leaves the merge as it was. It
// is for test/unit/merge_rules.bats, which runs the same conflicts through the gate's trial.
func RunRulesFinish(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 3 {
		return env.Fail(run.Usage, "train-rules-finish takes a folder, the rules and a message.")
	}
	rules := map[string]string{}
	if err := json.Unmarshal([]byte(args[1]), &rules); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the rules: %v.", err))
	}
	a := &assembly{ctx: ctx, env: env, te: newTrainEnv(env, nil), log: io.Discard}
	byRule, ok := a.finishByRule(ctx, args[0], rules, args[2])
	if !ok {
		return run.Error
	}
	return say(env, jsontext.Compact(byRule))
}
