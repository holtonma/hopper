package train

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/board"
	"github.com/holtonma/hopper/cli/internal/gh"
	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// The reasons that other code looks for.
const (
	conflicting = "conflicts with the default branch"
	merging     = "GitHub is still checking whether it merges"
	fromAFork   = "from a fork"
	tooMany     = "too many files to check (over 100)"
	draft       = "draft"
	otherStatus = "hopper item is "
	// GitHub's answer has the checks of another commit than the pull request's head: those say nothing.
	behind = "GitHub hasn't caught up with its head yet, so its CI isn't known"
)

// maxCar is how long a car may be as JSON: a train passes each of its cars to jq as one argument, which Linux keeps
// under 128 KB.
const maxCar = 100000

// builtinExclusions: a car can't change its own rules or hooks, or the CI it is graded on.
var builtinExclusions = []string{
	".hopper/*", ".claude/*", ".github/workflows/*", ".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS",
}

// car is a pull request that a train could take: one that is on the board, or that closes an issue on it.
type car struct {
	pull       gh.TrainPull
	repo       string
	kind       string // dependabot, pr or issue
	item       string // the ref on the board, in lower case, or "" when it closes several
	number     int    // of the item, or 0
	files      []carFile
	review     string   // the ID of the review that shows a SHIP of it, or ""
	reasons    []string // why it isn't ready
	exclusions []string // those of them that only the owner can do something about
}

type carFile struct{ path, change, previous string }

func (c *car) ref() string { return fmt.Sprintf("%s#%d", c.repo, c.pull.Number) }

func (c *car) ready() bool { return len(c.reasons) == 0 }

func (c *car) not(reason string) { c.reasons = append(c.reasons, reason) }

// exclude adds a reason that only the owner can do something about.
func (c *car) exclude(reason string) {
	c.not(reason)
	c.exclusions = append(c.exclusions, reason)
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// public is the car as train check --json shows it.
func (c *car) public() *jsontext.Object {
	var o jsontext.Object
	o.Set("pr", c.ref())
	o.Set("url", c.pull.URL)
	o.Set("title", c.pull.Title)
	o.Set("head", c.pull.Head)
	o.Set("kind", c.kind)
	o.Set("item", orNull(c.item))
	o.Set("reasons", list(c.reasons))
	o.Set("review", orNull(c.review))
	o.Set("ready", c.ready())
	return &o
}

// record is the car with all its data, but for its review and whether it is ready.
func (c *car) record() *jsontext.Object {
	found := []any{}
	for _, f := range c.files {
		var o jsontext.Object
		o.Set("path", f.path)
		o.Set("change", f.change)
		if f.previous != "" {
			o.Set("previous", f.previous)
		}
		found = append(found, &o)
	}
	var number any
	if c.number > 0 {
		number = c.number
	}
	var o jsontext.Object
	o.Set("pr", c.ref())
	o.Set("number", c.pull.Number)
	o.Set("url", c.pull.URL)
	o.Set("title", c.pull.Title)
	o.Set("head", c.pull.Head)
	o.Set("head_branch", c.pull.Branch)
	o.Set("kind", c.kind)
	o.Set("item", orNull(c.item))
	o.Set("item_number", number)
	o.Set("files", found)
	o.Set("file_count", c.pull.FileCount)
	o.Set("reasons", list(c.reasons))
	o.Set("exclusions", list(c.exclusions))
	return &o
}

// whole is the car as assemble and depart keep it in a train.
func (c *car) whole() *jsontext.Object {
	o := c.record()
	o.Set("review", orNull(c.review))
	o.Set("ready", c.ready())
	return o
}

var dependabot = regexp.MustCompile(`^(app/)?dependabot(\[bot\])?$`)

// findCars finds the cars among the pull requests, with the reasons that GitHub's answer and the board give.
func (g *gate) findCars(pulls []gh.TrainPull) {
	onBoard := map[string]board.Item{}
	for _, item := range g.board.Items {
		ref := jsontext.Lower(item.Ref)
		if _, twice := onBoard[ref]; !twice {
			onBoard[ref] = item
		}
	}
	for _, pull := range pulls {
		c := &car{pull: pull, repo: g.repo, kind: "issue"}
		var closes []gh.ClosedIssue
		for _, issue := range pull.Closes {
			if _, ok := onBoard[jsontext.Lower(issue.Ref)]; ok {
				closes = append(closes, issue)
			}
		}
		item, self := onBoard[jsontext.Lower(c.ref())]
		switch {
		case self:
			c.kind = "pr"
		case len(closes) == 1:
			item = onBoard[jsontext.Lower(closes[0].Ref)]
		case len(closes) == 0:
			continue
		}
		bot := dependabot.MatchString(pull.Author)
		if bot {
			c.kind = "dependabot"
		}
		if !self && len(closes) > 1 {
			c.not("closes several hopper issues")
		} else {
			c.item, c.number = jsontext.Lower(item.Ref), item.Number
			status := "Todo"
			if item.Status != nil {
				status = *item.Status
			}
			if jsontext.Lower(status) != "in review" {
				c.not(otherStatus + status + ", not In review")
			}
		}
		for _, f := range pull.Files {
			c.files = append(c.files, carFile{path: f.Path, change: f.Change})
		}
		c.state()
		if g.settings == nil {
			c.not("settings missing or invalid; CI and exclusions not checked")
		} else {
			c.ci(g.settings.Required(), g.settings.OptionalWhenSkipped())
			for _, why := range g.labelled(pull, closes, bot) {
				c.exclude(why)
			}
		}
		g.cars = append(g.cars, c)
	}
}

// state adds what GitHub says about the pull request itself.
func (c *car) state() {
	if c.pull.Draft {
		c.not(draft)
	}
	if c.pull.Fork {
		c.not(fromAFork)
	}
	switch c.pull.Mergeable {
	case "MERGEABLE":
	case "CONFLICTING":
		c.not(conflicting)
	default:
		c.not(merging)
	}
	if c.pull.FileCount > 100 {
		c.not(tooMany)
	}
}

var failedCheck = []string{"FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE"}

// pathsTrap is what to do about a check that may be skipped, when GitHub has no check of that name at all.
const pathsTrap = " (a workflow left out by its own paths: filter never reports; skip the job with an if: instead)"

// skipped returns what a skipped check counts as when the settings let it be skipped. GitHub also reports a job as
// skipped when one that it needs failed. A failed check blocks the car anyway, but only when it is among those that
// were read, and while it is run again the old skip still shows.
func (c *car) skipped() string {
	switch {
	case !c.pull.AllChecks:
		return "SKIPPED"
	case slices.ContainsFunc(c.pull.Checks, func(check gh.Check) bool { return check.Result == "PENDING" || check.Result == "EXPECTED" }):
		return "PENDING"
	}
	return "SUCCESS"
}

// ci adds each check that failed, and each required one that isn't green, at exactly the pull request's head. The
// optional ones may also be skipped. ci_state in lib/hopper/cmd_depart.sh has the same rules for a release PR.
func (c *car) ci(required, optional []string) {
	if c.pull.Checked != c.pull.Head {
		c.not(behind)
		return
	}
	var found []string
	for _, check := range c.pull.Checks {
		if slices.Contains(failedCheck, check.Result) {
			found = append(found, "CI: "+check.Name+" "+jsontext.Lower(check.Result))
		}
	}
	for _, name := range required {
		var results []string
		green, listed := true, slices.Contains(optional, name)
		for _, check := range c.pull.Checks {
			if check.Name == name {
				result := check.Result
				if listed && result == "SKIPPED" {
					result = c.skipped()
				}
				results = append(results, jsontext.Lower(result))
				green = green && result == "SUCCESS"
			}
		}
		slices.Sort(results)
		switch {
		case len(results) == 0 && listed:
			found = append(found, "CI: "+name+" has not run"+pathsTrap)
		case len(results) == 0:
			found = append(found, "CI: "+name+" has not run")
		case !green:
			found = append(found, "CI: "+name+" is "+strings.Join(slices.Compact(results), "/"))
		}
	}
	slices.Sort(found)
	c.reasons = append(c.reasons, slices.Compact(found)...)
}

// labelled returns the exclusions that a pull request's labels, texts and title give.
func (g *gate) labelled(pull gh.TrainPull, closes []gh.ClosedIssue, bot bool) []string {
	var why []string
	exclusions := g.settings.Exclusions()
	for _, label := range exclusions.Labels {
		if slices.Contains(pull.Labels, label) {
			why = append(why, "label "+label)
		}
	}
	texts := []string{jsontext.Lower(pull.Body)}
	for _, issue := range closes {
		texts = append(texts, jsontext.Lower(issue.Body))
	}
	for _, marker := range exclusions.Markers {
		if slices.ContainsFunc(texts, func(text string) bool { return strings.Contains(text, jsontext.Lower(marker)) }) {
			why = append(why, "marker "+marker)
		}
	}
	if bot && exclusions.DependabotMajor && majorBump(pull.Title) {
		why = append(why, "Dependabot major version bump (or a title hopper cannot read)")
	}
	return why
}

var versions = regexp.MustCompile(`from v?([0-9]+)[^ ]* to v?([0-9]+)`)

// majorBump says whether a Dependabot title is of a new major version. One without versions counts as that.
func majorBump(title string) bool {
	m := versions.FindStringSubmatch(title)
	return m == nil || m[1] != m[2]
}

// look adds what needs the files, git or another question to GitHub. Whatever can't be read or checked is a reason
// of its own: it must never look like "no problems".
func (g *gate) look(c *car) {
	known, knownExclusions := slices.Clone(c.reasons), slices.Clone(c.exclusions)
	if !c.pull.FilesRead && c.pull.FileCount <= 100 { // with more it isn't ready whatever their names are
		c.not("couldn't read its file names")
	}
	before := c.renames(g)
	var exclusions = builtinExclusions
	var rules map[string]string
	if g.settings != nil {
		exclusions = append(slices.Clone(exclusions), g.settings.Exclusions().Paths...)
		rules = g.settings.MergeRules()
	}
	for _, f := range c.files {
		if pathMatches(f.path, exclusions) {
			c.exclude("touches " + f.path)
		}
	}
	for _, path := range before {
		if pathMatches(path, exclusions) {
			c.exclude("touches " + path)
		}
	}
	if g.settings != nil {
		g.migrations(c, before)
	}
	if c.number > 0 {
		of := reviewed{repo: g.repo, head: c.pull.Head, branch: g.branch, checkout: g.checkout}
		id, why := reviewVerdict(g.ctx, g.env, c.number, of)
		if g.noLook && strings.HasPrefix(why, noCheckoutOf) {
			why = "couldn't look for the local checkout"
		}
		if c.review = id; id == "" {
			c.not("review: " + why)
		}
	}
	// GitHub doesn't know the repo's merge rules: try them.
	if len(rules) > 0 && g.checkout != "" && slices.Contains(c.reasons, conflicting) &&
		rulesSolve(g.ctx, g.checkout, "refs/remotes/origin/"+g.branch, c.pull.Head, rules) {
		solved := func(reason string) bool { return reason == conflicting }
		c.reasons, known = slices.DeleteFunc(c.reasons, solved), slices.DeleteFunc(known, solved)
	}
	// Without the reasons found here: a car that has any isn't in a train.
	bare := *c
	bare.reasons, bare.exclusions = known, knownExclusions
	if len(jsontext.Compact(bare.record())) > maxCar {
		c.not("its file names are too long to check (over 100 KB)")
	}
}

// renames gives the car's renamed files their old names, and returns those: a file is its own under both. A pull
// request with over 100 files can't be a car, so its renames aren't read.
func (c *car) renames(g *gate) []string {
	renamed := func(f carFile) bool { return f.change == "RENAMED" }
	if c.pull.FileCount > 100 || !slices.ContainsFunc(c.files, renamed) {
		return nil
	}
	found, err := g.client.Renames(g.ctx, g.repo, c.pull.Number)
	if err != nil {
		c.not("couldn't read the renamed files")
		return nil
	}
	var before []string
	for _, r := range found {
		before = append(before, r.Previous)
		for i := range c.files {
			if c.files[i].path == r.Path {
				c.files[i].previous = r.Previous
			}
		}
	}
	for _, f := range c.files {
		// Without its old name, a file could hide an exclusion, and a finding about it has no car.
		if renamed(f) && f.previous == "" {
			c.not("couldn't read the old name of " + f.path)
		}
	}
	return before
}

// migrations: a car may only add some, without the words that the settings forbid.
func (g *gate) migrations(c *car, before []string) {
	exclusions := g.settings.Exclusions()
	var added []string
	for _, f := range c.files {
		switch {
		case !pathMatches(f.path, exclusions.Migrations):
		case f.change != "ADDED" || strings.ContainsAny(f.path, "\n\t"): // git writes such a name in another way
			c.exclude("changes an existing migration " + f.path)
		default:
			added = append(added, f.path)
		}
	}
	for _, path := range before {
		if pathMatches(path, exclusions.Migrations) {
			c.exclude("migration " + path + " was renamed")
		}
	}
	if len(added) == 0 || len(exclusions.Forbid) == 0 {
		return
	}
	diff, err := g.client.PullDiff(g.ctx, g.repo, c.pull.Number)
	if err != nil {
		c.not("couldn't read the diff to check migrations")
		return
	}
	found, ok := forbidden(diff, added, exclusions.Forbid)
	if !ok {
		c.not("couldn't read the diff to check migrations")
	}
	for _, why := range found {
		c.exclude(why)
	}
}

// hunk is the line before a part of a file in a diff, with how many lines that part has in the new file.
var hunk = regexp.MustCompile(`^@@ -[0-9]+(?:,[0-9]+)? \+[0-9]+(?:,([0-9]+))? @@`)

// forbidden returns the files whose added lines in a diff have one of the words, as reasons. ok is false when it
// can't read the name of a file.
func forbidden(diff string, added, words []string) (found []string, ok bool) {
	file, ok := "", true
	left := 0 // lines of the new file that are still to come in this hunk: there, "+++ " is an added line
	for line := range strings.SplitSeq(diff, "\n") {
		if m := hunk.FindStringSubmatch(line); m != nil {
			left = 1
			if n, err := strconv.Atoi(m[1]); err == nil {
				left = n
			}
			continue
		}
		if strings.HasPrefix(line, "diff --git ") { // never in a hunk, where each line has a sign or a space first
			left = 0
		}
		if name, header := strings.CutPrefix(line, "+++ "); header && left == 0 {
			var err error
			if file, err = newName(name); err != nil {
				ok = false
			}
			continue
		}
		if left > 0 && (strings.HasPrefix(line, "+") || strings.HasPrefix(line, " ")) {
			left--
		}
		if file == "" || !strings.HasPrefix(line, "+") || !slices.Contains(added, file) {
			continue
		}
		for _, word := range words {
			if word = jsontext.Lower(word); strings.Contains(jsontext.Lower(line), word) {
				found = append(found, "migration "+file+" adds "+word)
			}
		}
	}
	slices.Sort(found)
	return slices.Compact(found), ok
}

// newName reads the name after "+++ ", or "" for a file that was deleted. git adds a tab to a name with a space, and
// quotes one with a character beyond ASCII, a quote or a backslash as C does, which Go reads too.
func newName(name string) (string, error) {
	name = strings.TrimSuffix(name, "\t")
	if strings.HasPrefix(name, `"`) {
		var err error
		if name, err = strconv.Unquote(name); err != nil {
			return "", err
		}
	}
	if file, ok := strings.CutPrefix(name, "b/"); ok {
		return file, nil
	}
	return "", nil
}

var failedReason = regexp.MustCompile(`(failure|error|cancelled|timed_out|action_required|startup_failure)$`)

// sendBack returns the cars In review (and not drafts) that no train can take until their lane works on them: their
// CI failed, or GitHub says they conflict with the default branch. That has to be a settled answer. While GitHub is
// still checking, the reason is another one, and when it is behind with the head, nothing it says counts.
func sendBack(cars []*car) []any {
	back := []any{}
	for _, c := range cars {
		if c.item == "" || slices.ContainsFunc(c.reasons, func(reason string) bool {
			return strings.HasPrefix(reason, otherStatus) || reason == draft || reason == behind
		}) {
			continue
		}
		var failures []string
		for _, reason := range c.reasons {
			if strings.HasPrefix(reason, "CI: ") && failedReason.MatchString(reason) {
				failures = append(failures, strings.Replace(reason, " is ", " ", 1))
			}
		}
		conflict := slices.Contains(c.reasons, conflicting)
		if len(failures) == 0 && !conflict {
			continue
		}
		slices.Sort(failures)
		o := c.whole()
		o.Set("ci_failures", list(slices.Compact(failures)))
		o.Set("conflict", conflict)
		back = append(back, o)
	}
	return back
}

// excluded returns the items In review whose pull requests only the owner can merge: each has an exclusion, and
// nothing is left for a lane to do. Being from a fork or having over 100 files never changes, so those don't count.
func excluded(cars []*car) []any {
	byItem := map[string][]*car{}
	for _, c := range cars {
		if c.item != "" {
			byItem[c.item] = append(byItem[c.item], c)
		}
	}
	found := []any{}
	var items []string
	for item := range byItem {
		items = append(items, item)
	}
	slices.Sort(items)
	for _, item := range items {
		if slices.ContainsFunc(byItem[item], func(c *car) bool { return !c.onlyOwner() }) {
			continue
		}
		prs, each := []any{}, []any{}
		for _, c := range byItem[item] {
			var o jsontext.Object
			o.Set("pr", c.ref())
			o.Set("why", list(c.reasons))
			prs, each = append(prs, c.ref()), append(each, &o)
		}
		var o jsontext.Object
		o.Set("item", item)
		o.Set("prs", prs)
		o.Set("cars", each)
		found = append(found, &o)
	}
	return found
}

func (c *car) onlyOwner() bool {
	return len(c.exclusions) > 0 && !slices.ContainsFunc(c.reasons, func(reason string) bool {
		return reason != fromAFork && reason != tooMany && !slices.Contains(c.exclusions, reason)
	})
}

var (
	unfinished = regexp.MustCompile(`^CI: .+ is (?:(?:pending|expected|success)/)*(?:pending|expected|success)$`)
	notRun     = regexp.MustCompile(`^CI: .+ has not run(?:` + regexp.QuoteMeta(pathsTrap) + `)?$`)
)

// pendingCI returns the cars that only wait for CI, or for GitHub to work something out: soon ready, and no event
// says when. A required check that hasn't run doesn't count alone; it may never run.
func pendingCI(cars []*car) []string {
	soon := func(reason string) bool {
		return reason == merging || reason == behind || unfinished.MatchString(reason)
	}
	var pending []string
	for _, c := range cars {
		if c.item != "" && slices.ContainsFunc(c.reasons, soon) &&
			!slices.ContainsFunc(c.reasons, func(reason string) bool { return !soon(reason) && !notRun.MatchString(reason) }) {
			pending = append(pending, c.ref())
		}
	}
	return pending
}

// checkText is the line of a car in train check.
func (c *car) checkText() string {
	line := "not ready "
	if c.ready() {
		line = "ready     "
	}
	line += " " + c.ref()
	if c.item != "" && c.item != jsontext.Lower(c.ref()) {
		line += " (closes " + c.item + ")"
	}
	line += "  " + c.pull.Title
	if !c.ready() {
		line += ": " + strings.Join(c.reasons, "; ")
	}
	return line
}

// plural is hopper's "N car(s)".
func plural(n int) string { return strconv.Itoa(n) + " car(s)" }
