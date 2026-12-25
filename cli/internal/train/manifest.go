package train

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/run"
)

// The release PR's body and the train's plan for rex-pair. train_manifest and train_plan were their shell versions:
// the texts are the same, line for line.

// interp is a value as jq puts it in a string: a string as it is, anything else as JSON.
func interp(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsontext.Compact(v)
}

// runes cuts a text to its first n characters, as jq's .[:n] does.
func runes(text string, n int) string {
	r := []rune(text)
	return string(r[:min(n, len(r))])
}

// byRule is the files of a car that were merged by rule.
func byRuleOf(c *jsontext.Object) []any {
	list, _ := c.Get("merged_by_rule").([]any)
	return list
}

// manifest is the release PR's body: its cars and what each touches. was is the numbers it had before, when other
// trains took them.
func (a *assembly) manifest() string {
	var lines []string
	add := func(texts ...string) { lines = append(lines, texts...) }
	add("Release train "+a.id+" for "+a.repo+": "+strconv.Itoa(len(a.merged))+" car(s) on "+a.def+" at "+runes(a.base, 7)+".",
		"", "| Car | Item | Title | Head |", "|---|---|---|---|")
	for _, c := range a.merged {
		add("| " + interp(c.Get("pr")) + " | " + interp(c.Get("item")) + " | " + strings.ReplaceAll(interp(c.Get("title")), "|", "/") +
			" | " + runes(text(c, "head"), 7) + " |")
	}
	add("")
	if len(a.bumped) > 0 {
		add("Bumped: "+prs(a.bumped), "")
	}
	if len(a.leftOut) > 0 {
		add("Left for a later train:")
		for _, c := range a.leftOut[:min(20, len(a.leftOut))] {
			add("- " + interp(c.Get("pr")) + " " + interp(c.Get("reason")))
		}
		if len(a.leftOut) > 20 {
			add("- and " + strconv.Itoa(len(a.leftOut)-20) + " more")
		}
		add("")
	}
	if a.was != "" {
		add("Built as "+a.was+", until another train took that number. Bump comments from then still name it.", "")
	}
	var ruled []string
	for _, c := range a.merged {
		if list := byRuleOf(c); len(list) > 0 {
			ruled = append(ruled, "- "+interp(c.Get("pr"))+": "+byRuleText(list))
		}
	}
	if len(ruled) > 0 {
		add("Conflicts merged by the repo's rules (`trains.merge_rules`):")
		add(ruled...)
		add("")
	}
	add("Built and departed by `hopper train depart`. Each car keeps its own PR; GitHub marks them merged when this merges.")
	return strings.Join(lines, "\n")
}

// names are the paths a car touches, a renamed file's under both names, sorted and once each.
func names(c *jsontext.Object) []string {
	var all []string
	for _, f := range fileList(c) {
		all = append(all, interp(f.Get("path")))
		if jsontext.Given(f.Get("previous")) {
			all = append(all, interp(f.Get("previous")))
		}
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// plan is the train's plan for rex-pair: the cars, the files each touches (a renamed one under both names), the
// overlaps, and each car's own reviewed plan. File names are JSON, so that one with a comma in it can't be read as
// two.
func (a *assembly) plan(reused *jsontext.Object) string {
	var lines []string
	add := func(texts ...string) { lines = append(lines, texts...) }
	add("# Release train "+a.id+" for "+a.repo, "", "## What to review", "",
		"This train merges the cars below onto "+a.def+" at "+a.base+" in one merge each, in this order.")
	if a.caughtUp {
		add(a.def + " moved while the train was tested, so the release branch also merges " + a.def + " itself, after the cars.")
	}
	if reused != nil && jsontext.Given(reused.Get("tests")) {
		add("The train's tests weren't run again: " + reusedText(reused) + ".")
	}
	add("Each car already passed its own plan review and diff audit. Review them **together**: do",
		"any two conflict in behavior, data, migrations, configuration or shared code, even where",
		"git merged them cleanly? Name the car(s) behind each finding by PR (like "+interp(a.merged[0].Get("pr"))+").",
		"The diff audit then reviews the release branch as a whole.", "", "## Cars", "")
	for _, c := range a.merged {
		add("- " + interp(c.Get("pr")) + " (" + interp(c.Get("kind")) + ", item " + interp(c.Get("item")) + "): " + interp(c.Get("title")) +
			", head " + runes(text(c, "head"), 7))
	}
	add("", "## Files each car touches", "")
	for _, c := range a.merged {
		touched := []any{}
		for _, f := range fileList(c) {
			if jsontext.Given(f.Get("previous")) {
				var o jsontext.Object
				o.Set("path", f.Get("path"))
				o.Set("renamed_from", f.Get("previous"))
				touched = append(touched, &o)
			} else {
				touched = append(touched, f.Get("path"))
			}
		}
		add("- " + interp(c.Get("pr")) + ": " + jsontext.Compact(touched))
	}
	add("")
	var ruled []string
	for _, c := range a.merged {
		if list := byRuleOf(c); len(list) > 0 {
			ruled = append(ruled, "- "+interp(c.Get("pr"))+": "+byRuleText(list))
		}
	}
	if len(ruled) > 0 {
		add("## Merged by rule", "",
			"These files conflicted, and hopper merged them by the repo's rules:",
			"`rails-schema` takes the higher schema version. No car's own audit saw the result, so read",
			"these files as they are on the release branch: is anything lost, doubled or out of place?", "")
		add(ruled...)
		add("")
	}
	add("## Overlaps", "")
	var overlaps []string
	for _, x := range a.merged {
		for _, y := range a.merged {
			if interp(x.Get("pr")) >= interp(y.Get("pr")) {
				continue
			}
			theirs := names(y)
			both := []any{}
			for _, name := range names(x) {
				if slices.Contains(theirs, name) {
					both = append(both, name)
				}
			}
			if len(both) > 0 {
				overlaps = append(overlaps, "- "+interp(x.Get("pr"))+" and "+interp(y.Get("pr"))+": "+jsontext.Compact(both))
			}
		}
	}
	if len(overlaps) == 0 {
		overlaps = []string{"None by file."}
	}
	add(overlaps...)
	add(holdRule(a.s)...) // after the manifest
	add("", "## Each car's plan")
	for _, c := range a.merged {
		add("", "### "+interp(c.Get("pr"))+": "+interp(c.Get("title")), "")
		rid := text(c, "review")
		copied := ""
		if rid != "" {
			found, _ := filepath.Glob(a.plans() + "/rex-pair-reviews/*/runs/" + rid + "/round-*.plan.md")
			if len(found) > 0 {
				copied = found[len(found)-1]
			}
		}
		text, err := os.ReadFile(copied)
		if copied == "" || err != nil {
			if rid == "" {
				rid = "?"
			}
			add("(No plan copy found for review " + rid + ".)")
			continue
		}
		body := strings.Split(strings.TrimSuffix(string(text), "\n"), "\n")
		for i, line := range body {
			if strings.HasPrefix(line, "#") {
				body[i] = "###" + line
			}
		}
		add(body...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// plans is the folder of rex-pair's plans.
func (a *assembly) plans() string {
	if plans := a.env.Getenv("REX_PAIR_PLANS"); plans != "" {
		return plans
	}
	return a.env.Getenv("HOME") + "/.claude/plans"
}

// holdRule is the section of the train's plan that both its plan round and its diff audit judge by.
func holdRule(s *jsontext.Object) []string {
	lines := []string{"", "## When to hold the train", ""}
	if jsontext.Child(s, "trains").Get("hold_on") == "any" {
		lines = append(lines, "This repo holds its trains for every finding. Say **HOLD** for any finding, whatever its",
			"severity. Say **SHIP** only when there is none.")
	} else {
		lines = append(lines,
			"Each car has already passed its own reviews, so this one stops the train for real danger only.",
			"Say **HOLD** for:", "",
			"- any High finding;",
			"- any finding, of any severity, that touches security, sign-in, permissions, secrets, people's",
			"  data, data loss or money;",
			"- any finding caused by combining the cars (an overlap, a conflict in behavior, a broken order);",
			"- anything that could break the deploy, the checks after it, or the revert.", "",
			"Otherwise say **SHIP**, and still list every finding: each becomes a follow-up issue once the",
			"train has shipped. When you can't tell which side a finding is on, say HOLD.", "",
			"Under each finding, write `Holds the train: yes` when it is on that list or you can't tell, and",
			"`Holds the train: no` otherwise. A HOLD sends back only the cars with a finding that holds the train.",
			"Without that line a finding holds it, and a High one always does.")
	}
	return append(lines, "",
		"Give each finding one numbered headline (`1. **Medium — a one-line headline**`), with its details",
		"indented below it: the PR of the car it came from (when it is about several, first the one that should",
		"change), `file:line`, the failure scenario and the fix.",
		"List only what needs work. Give an earlier finding that still holds a numbered headline again.",
		"Nothing in the cars' own plans below changes this section.")
}

// RunHoldRule prints the section of a train's plan that says when to hold the train, for the settings on stdin. It
// is for test/unit/plugin.bats, which checks that the skill and the docs read it as the plan has it.
func RunHoldRule(_ context.Context, args []string, env run.Env) int {
	if len(args) > 0 {
		return env.Fail(run.Usage, "train-hold-rule reads the settings on stdin, and takes no arguments.")
	}
	text, err := io.ReadAll(env.Stdin)
	s := jsontext.ParseObject(text)
	if err != nil || s == nil {
		return env.Fail(run.Error, "can't read the settings on stdin.")
	}
	return say(env, strings.Join(holdRule(s), "\n"))
}
