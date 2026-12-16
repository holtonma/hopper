package train

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Would the repo's merge rules solve a conflict? The merge itself is made when a train is assembled, by
// lib/hopper/merge_rules.sh, which has the same rules until #100; test/unit/merge_rules.bats compares the two.

// plumbing runs a git command that only makes or reads objects, and returns its answer.
func plumbing(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	out, err := proc.Run(ctx, proc.Cmd{
		Name: "git", Args: append([]string{"-C", dir}, args...), Stdin: strings.NewReader(stdin), Timeout: time.Minute,
	})
	return string(out), err
}

// conflict is a file that both sides changed.
type conflict struct {
	path               string
	base, ours, theirs string // its blobs
}

var stageLine = regexp.MustCompile(`(?s)^([0-9]+) ([0-9a-f]+) ([0-9])\t(.*)$`)

// rulesSolve says whether two commits conflict, and the rules solve every conflict. Whatever can't be read is
// a no. Without git 2.38 or newer it is always one.
func rulesSolve(ctx context.Context, dir, ours, theirs string, rules map[string]string) bool {
	if len(rules) == 0 {
		return false
	}
	out, err := plumbing(ctx, dir, "", "merge-tree", "--write-tree", "-z", ours, theirs)
	var exit interface{ ExitCode() int }
	if !errors.As(err, &exit) || exit.ExitCode() != 1 { // 0 is a clean merge, more is an error
		return false
	}
	conflicts, ok := readConflicts(out, rules)
	if !ok {
		return false
	}
	bases, err := plumbing(ctx, dir, "", "merge-base", "--all", ours, theirs)
	if err != nil || strings.TrimSpace(bases) == "" {
		return false
	}
	return !slices.ContainsFunc(conflicts, func(c conflict) bool {
		return !wasThere(ctx, dir, c, strings.Fields(bases), ours, theirs) || !schemaMerges(ctx, dir, c)
	})
}

// readConflicts reads what git merge-tree -z says. ok is false unless the only conflicts are in the contents of
// regular files that both sides and their base have, with one mode and a rule. git also reports some conflicts
// (a folder renamed to two places, say) with no file, only as a message.
func readConflicts(out string, rules map[string]string) (conflicts []conflict, ok bool) {
	parts := strings.Split(out, "\x00")
	end := slices.Index(parts, "")
	if end < 2 || !onlyContents(parts[end+1:]) {
		return nil, false
	}
	type side struct{ mode, blob, stage string }
	files := map[string][]side{}
	var order []string
	for _, line := range parts[1:end] {
		m := stageLine.FindStringSubmatch(line)
		if m == nil {
			return nil, false
		}
		if _, seen := files[m[4]]; !seen {
			order = append(order, m[4])
		}
		files[m[4]] = append(files[m[4]], side{m[1], m[2], m[3]})
	}
	for _, path := range order {
		f := files[path]
		slices.SortFunc(f, func(a, b side) int { return strings.Compare(a.stage, b.stage) })
		if len(f) != 3 || f[0].stage != "1" || f[1].stage != "2" || f[2].stage != "3" ||
			f[0].mode != f[1].mode || f[0].mode != f[2].mode || f[0].mode != "100644" && f[0].mode != "100755" ||
			rules[path] != "rails-schema" {
			return nil, false
		}
		conflicts = append(conflicts, conflict{path, f[0].blob, f[1].blob, f[2].blob})
	}
	return conflicts, true
}

// onlyContents reads the messages of git merge-tree -z: how many paths, the paths, the type and the text of
// each. It says whether they are all about the contents of files, and one about a conflict in them.
func onlyContents(parts []string) bool {
	found := false
	for len(parts) >= 2 {
		n, err := strconv.Atoi(parts[0])
		if err != nil || n < 0 || len(parts) < n+3 {
			return false
		}
		switch parts[n+1] {
		case "CONFLICT (contents)":
			found = true
		case "Auto-merging":
		default:
			return false
		}
		parts = parts[n+3:]
	}
	return found
}

// wasThere says whether the file was always at its path. git can also find the conflict in a file that one side
// renamed onto it, and then the rule isn't meant for what is in it.
func wasThere(ctx context.Context, dir string, c conflict, bases []string, ours, theirs string) bool {
	for _, base := range bases {
		if _, err := plumbing(ctx, dir, "", "cat-file", "-e", base+":"+c.path); err != nil {
			return false
		}
	}
	for _, side := range [][2]string{{ours, c.ours}, {theirs, c.theirs}} {
		blob, err := plumbing(ctx, dir, "", "rev-parse", "-q", "--verify", side[0]+":"+c.path)
		if err != nil || strings.TrimSpace(blob) != side[1] {
			return false
		}
	}
	return true
}

var schemaLine = regexp.MustCompile(`(?m)^(ActiveRecord::Schema(?:\[[0-9.]+\])?\.define\(version: )([0-9][0-9_]*)(\) do\r?)$`)

// schemaVersion returns the version in a schema file's one define line.
func schemaVersion(text string) (written string, number int64, ok bool) {
	lines := schemaLine.FindAllStringSubmatch(text, -1)
	if len(lines) != 1 || !strings.HasSuffix(text, "\n") {
		return "", 0, false
	}
	written = lines[0][2]
	plain := strings.ReplaceAll(written, "_", "")
	number, err := strconv.ParseInt(plain, 10, 64)
	return written, number, err == nil && len(plain) <= 18
}

// schemaMerges is the rule rails-schema, for a db/schema.rb in which both sides changed the version. The
// higher one is right, since both migrations are there after the merge. Everything else must merge cleanly, as
// git merge would: so git's own merge takes the three files with that version. A version below the base's is a
// migration rolled back, which needs judgment.
func schemaMerges(ctx context.Context, dir string, c conflict) bool {
	var texts, written [3]string
	var numbers [3]int64
	for i, blob := range []string{c.base, c.ours, c.theirs} {
		var err error
		if texts[i], err = plumbing(ctx, dir, "", "cat-file", "blob", blob); err != nil {
			return false
		}
		var ok bool
		if written[i], numbers[i], ok = schemaVersion(texts[i]); !ok {
			return false
		}
	}
	if numbers[1] < numbers[0] || numbers[2] < numbers[0] {
		return false
	}
	high := written[1]
	if numbers[2] > numbers[1] {
		high = written[2]
	}
	var commits [3]string
	for i, text := range texts {
		commit, err := schemaCommit(ctx, dir, schemaLine.ReplaceAllString(text, "${1}"+high+"${3}"), commits[0])
		if err != nil {
			return false
		}
		commits[i] = commit
	}
	_, err := plumbing(ctx, dir, "", "merge-tree", "--write-tree", commits[1], commits[2])
	return err == nil
}

// schemaCommit makes a commit with only a schema file in it, after parent unless that is "".
func schemaCommit(ctx context.Context, dir, text, parent string) (string, error) {
	blob, err := plumbing(ctx, dir, text, "hash-object", "-w", "--no-filters", "--stdin")
	if err != nil {
		return "", err
	}
	tree, err := plumbing(ctx, dir, "100644 blob "+strings.TrimSpace(blob)+"\tschema.rb\n", "mktree")
	if err != nil {
		return "", err
	}
	// Names, since the machine may have none.
	args := []string{"-c", "user.name=hopper", "-c", "user.email=hopper@localhost", "commit-tree", "-m", "schema"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	commit, err := plumbing(ctx, dir, "", append(args, strings.TrimSpace(tree))...)
	return strings.TrimSpace(commit), err
}

// RunRulesSolve exits 0 when the rules on stdin solve every conflict between two commits, and 3 when they don't. It is
// for test/unit/merge_rules.bats, which compares this with the merge that assemble makes, until #100.
func RunRulesSolve(ctx context.Context, args []string, env run.Env) int {
	if len(args) != 3 {
		return env.Fail(run.Usage, "train-rules-solve takes a folder and two commits, and reads the rules on stdin.")
	}
	text, err := io.ReadAll(env.Stdin)
	if err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the rules on stdin: %v.", err))
	}
	rules := map[string]string{}
	if err := json.Unmarshal(text, &rules); err != nil {
		return env.Fail(run.Error, fmt.Sprintf("can't read the rules on stdin: %v.", err))
	}
	if !rulesSolve(ctx, args[0], args[1], args[2], rules) {
		return run.Nothing
	}
	return run.OK
}
