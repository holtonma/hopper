package settings

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// pattern is an expression for a whole text. As in jq, where these rules come from, the text may
// have one line end after it.
func pattern(expression string) func(any) bool {
	whole := regexp.MustCompile(`^(?:` + expression + `)\n?\z`)
	return func(v any) bool {
		s, ok := v.(string)
		return ok && whole.MatchString(s)
	}
}

var (
	isSlug     = pattern(`[a-z0-9-]+`)
	isTime     = pattern(`(?:[01][0-9]|2[0-3]):[0-5][0-9]`)
	isStamp    = pattern(`[0-9]{4}-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12][0-9]|3[01])T(?:[01][0-9]|2[0-3]):[0-5][0-9]`)
	isHTTPS    = pattern(`https://[^\s\v\x{85}\p{Z}]+`)
	isWorkflow = pattern(`[A-Za-z0-9._-]+\.ya?ml`)
	isEnvName  = pattern(`[A-Z_][A-Z0-9_]*`)

	secretName   = regexp.MustCompile(`(^|_)(KEY|TOKEN)$|SECRET|PASSWORD|PASSWD|CREDENTIAL`)
	reservedName = regexp.MustCompile(`^(HOPPER_|GH_|GIT_|XDG_|BASH|LD_|DYLD_)|^(HOME|ENV|SHELLOPTS|IFS|UID|EUID|PPID)$`)
)

func isBool(v any) bool { _, ok := v.(bool); return ok }

func isText(v any) bool { s, ok := v.(string); return ok && s != "" }

func isDay(v any) bool {
	return slices.Contains([]any{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}, v)
}

// isPlain says whether a value is a text on one line, without control characters.
func isPlain(v any) bool {
	s, ok := v.(string)
	return ok && !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f })
}

func isFolder(v any) bool {
	s, _ := v.(string)
	return isPlain(v) && (strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/")) && !strings.Contains(s, ":")
}

// isRepoPath says whether a text is the path of one file in a repo, as git writes it.
func isRepoPath(path string) bool {
	return isPlain(path) && !slices.ContainsFunc(strings.Split(path, "/"), func(part string) bool {
		return part == "" || part == "." || part == ".."
	})
}

// all says whether a value is a list whose items all pass.
func all(v any, pass func(any) bool) bool {
	items, ok := v.([]any)
	return ok && !slices.ContainsFunc(items, func(item any) bool { return !pass(item) })
}

// some is all, for a list that may not be empty.
func some(v any, pass func(any) bool) bool { return all(v, pass) && len(list(v)) > 0 }

func isTexts(v any) bool { return all(v, isText) }

// isCommand says whether a value is a list of words.
func isCommand(v any) bool { return some(v, isText) }

// number returns a number, or NaN for anything else.
func number(v any) float64 {
	n, ok := v.(json.Number)
	if !ok {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(n.String(), 64) // out of range: infinite, which is right here
	return f
}

// checker collects the problems of the settings.
type checker struct{ problems []string }

func (c *checker) add(format string, args ...any) {
	c.problems = append(c.problems, fmt.Sprintf(format, args...))
}

// object checks that a value is an object with all the required keys, and no others than the
// allowed ones. Of anything else it returns an empty one, so its parts aren't checked.
func (c *checker) object(where string, v any, allowed, required []string) *jsontext.Object {
	o, ok := v.(*jsontext.Object)
	if !ok {
		c.add("%s must be an object", where)
		return &jsontext.Object{}
	}
	for _, key := range slices.Sorted(slices.Values(o.Keys())) {
		if !slices.Contains(allowed, key) {
			c.add(`%s: unknown key "%s"`, where, key)
		}
	}
	for _, key := range required {
		if !o.Has(key) {
			c.add(`%s: missing "%s"`, where, key)
		}
	}
	return o
}

// has checks a key of o, when it is there.
func (c *checker) has(o *jsontext.Object, key string, pass func(any) bool, problem string) {
	if o.Has(key) && !pass(o.Get(key)) {
		c.add("%s", problem)
	}
}

// whole checks that a key of o, when it is there, is a whole number in a range.
func (c *checker) whole(o *jsontext.Object, where, key string, low, high float64) {
	c.has(o, key, func(v any) bool {
		n := number(v)
		return n == math.Floor(n) && n >= low && n <= high
	}, fmt.Sprintf("%s.%s must be a whole number from %g to %g", where, key, low, high))
}

func keys(names ...string) []string { return names }

// check returns every problem with the settings, in the order of docs/conductor.md.
func check(doc *jsontext.Object) []string {
	c := &checker{}
	c.object("settings", doc, keys("version", "lanes", "trains", "windows", "setup", "tests", "ci", "deploy",
		"post_deploy", "env", "exclusions", "guard", "notify", "why"),
		keys("version", "lanes", "trains", "windows", "tests", "ci", "deploy", "exclusions"))
	c.has(doc, "version", func(v any) bool { return number(v) == 1 }, "version must be 1")
	for _, part := range []struct {
		key   string
		check func(any)
	}{
		{"lanes", c.lanes},
		{"trains", c.trains},
		{"windows", c.windows},
		{"setup", c.setup},
		{"tests", c.tests},
		{"ci", c.ci},
		{"deploy", c.deploy},
		{"post_deploy", c.postDeploy},
		{"env", c.env},
		{"exclusions", c.exclusions},
		{"guard", c.guard},
		{"notify", c.notify},
	} {
		if doc.Has(part.key) {
			part.check(doc.Get(part.key))
		}
	}
	return c.problems
}

func (c *checker) lanes(v any) {
	// One list, or the older way to write the same: the first reviewer, and those after it.
	given := object(v)
	older := given.Has("reviewer") || given.Has("fallback")
	order := "reviewers"
	if older && !given.Has("reviewers") {
		order = "reviewer"
	}
	o := c.object("lanes", v, keys("count", "reviewers", "reviewer", "fallback"), keys("count", order))
	c.whole(o, "lanes", "count", 1, 20)
	before := len(c.problems)
	if older && o.Has("reviewers") {
		c.add("lanes.reviewers can't be combined with lanes.reviewer or lanes.fallback; use lanes.reviewers alone")
	}
	c.has(o, "reviewers", func(v any) bool { return some(v, isSlug) },
		"lanes.reviewers must be a non-empty list of reviewer names, first choice first")
	c.has(o, "reviewer", isSlug, "lanes.reviewer must be a reviewer name (a-z, 0-9, -)")
	c.has(o, "fallback", func(v any) bool { return all(v, isSlug) }, "lanes.fallback must be a list of reviewer names")
	if len(c.problems) > before {
		return
	}
	names := reviewers(o)
	for i, name := range names {
		if first := slices.Index(names, name); first < i {
			if !slices.Contains(names[first+1:i], name) { // said once, however often it is there
				c.add("lanes: the reviewer %s is there more than once; name each reviewer once", name)
			}
		} else if !slices.Contains(knownReviewers, name) {
			c.add("lanes: %s is not a reviewer that rex-pair has; use %s", name, strings.Join(knownReviewers, ", "))
		}
	}
}

// knownReviewers are the reviewers that rex-pair has.
var knownReviewers = []string{"agy", "agy-claude", "claude", "codex"}

// reviewers returns the one order of reviewers that lanes has, whichever way it was written. As
// isSlug lets a name end with a line end, that is dropped here.
func reviewers(lanes *jsontext.Object) []string {
	written := list(lanes.Get("reviewers"))
	if !lanes.Has("reviewers") {
		if lanes.Has("reviewer") {
			written = append(written, lanes.Get("reviewer"))
		}
		written = append(written, list(lanes.Get("fallback"))...)
	}
	var names []string
	for _, name := range written {
		names = append(names, strings.TrimSuffix(jsontext.Text(name), "\n"))
	}
	return names
}

func (c *checker) trains(v any) {
	o := c.object("trains", v, keys("cars_per_train", "every_hours", "per_day", "review", "hold_on", "bump_after_failed", "merge_rules", "reuse_checks"),
		keys("cars_per_train", "every_hours", "per_day"))
	c.whole(o, "trains", "cars_per_train", 1, 20)
	c.has(o, "review", isBool, "trains.review must be true or false")
	c.has(o, "hold_on", func(v any) bool { return v == "danger" || v == "any" }, `trains.hold_on must be "danger" or "any"`)
	c.has(o, "reuse_checks", isBool, "trains.reuse_checks must be true or false")
	c.whole(o, "trains", "bump_after_failed", 1, 5)
	c.whole(o, "trains", "per_day", 1, 50)
	c.has(o, "every_hours", func(v any) bool { return number(v) > 0 }, "trains.every_hours must be a number above 0")
	if o.Has("merge_rules") {
		c.mergeRules(o.Get("merge_rules"), o.Get("review") == false)
	}
}

// mergeRules checks the files that trains merge by rule, and the rule of each.
func (c *checker) mergeRules(v any, unreviewed bool) {
	rules, ok := v.(*jsontext.Object)
	if !ok {
		c.add(`trains.merge_rules must be an object of paths and rules, like {"db/schema.rb": "rails-schema"}`)
		return
	}
	for _, path := range rules.Keys() {
		if !isRepoPath(path) {
			c.add("trains.merge_rules: %s must be the path of one file in the repo, like db/schema.rb", jsontext.Compact(path))
		}
		if rules.Get(path) != "rails-schema" {
			c.add("trains.merge_rules: the rule of %s must be rails-schema", jsontext.Compact(path))
		}
	}
	if unreviewed && len(rules.Keys()) > 0 {
		c.add("trains.merge_rules needs trains.review: only the train's review reads what the rules merged")
	}
}

func (c *checker) windows(v any) {
	o := c.object("windows", v, keys("timezone", "open", "blackouts"), keys("timezone", "open"))
	c.has(o, "timezone", isText, "windows.timezone must be a time zone name")
	if o.Has("open") {
		windows := list(o.Get("open"))
		if len(windows) == 0 {
			c.add("windows.open must be a non-empty list")
		}
		for i, w := range windows {
			c.open(fmt.Sprintf("windows.open[%d]", i), w)
		}
	}
	if o.Has("blackouts") {
		blackouts, ok := o.Get("blackouts").([]any)
		if !ok {
			c.add("windows.blackouts must be a list")
		}
		for i, b := range blackouts {
			c.blackout(fmt.Sprintf("windows.blackouts[%d]", i), b)
		}
	}
}

func (c *checker) open(where string, v any) {
	o := c.object(where, v, keys("days", "from", "to", "why"), keys("days", "from", "to"))
	c.has(o, "days", func(v any) bool { return some(v, isDay) },
		where+".days must be a non-empty list of mon, tue, wed, thu, fri, sat, sun")
	if !o.Has("from") || !o.Has("to") {
		return
	}
	from, to := o.Get("from"), o.Get("to")
	if !isTime(from) || !isTime(to) && to != "24:00" {
		c.add("%s: from and to must be HH:MM", where)
	} else if jsontext.Text(from) >= jsontext.Text(to) {
		c.add("%s: from must be before to (split an overnight window in two)", where)
	}
}

func (c *checker) blackout(where string, v any) {
	o := c.object(where, v, keys("from", "to", "why"), keys("from", "to"))
	if !o.Has("from") || !o.Has("to") {
		return
	}
	from, to := o.Get("from"), o.Get("to")
	if !isStamp(from) || !isStamp(to) {
		c.add("%s: from and to must be YYYY-MM-DDTHH:MM", where)
	} else if jsontext.Text(from) >= jsontext.Text(to) {
		c.add("%s: from must be before to", where)
	}
}

// setup is what always runs before the tests, also when those are skipped. An empty one says that there is none.
func (c *checker) setup(v any) {
	if !all(v, isCommand) {
		c.add(`setup must be a list of commands, each a list of words like ["npm", "ci"]`)
		return
	}
	c.oneLine("setup", list(v)...)
}

func (c *checker) tests(v any) {
	if !some(v, isCommand) {
		c.add(`tests must be a non-empty list of commands, each a list of words like ["make", "check"]`)
		return
	}
	c.oneLine("tests", list(v)...)
}

func (c *checker) ci(v any) {
	o := c.object("ci", v, keys("required", "optional_when_skipped", "timeout_minutes"), keys("required"))
	c.has(o, "required", func(v any) bool { return some(v, isText) }, "ci.required must be a non-empty list of check names")
	c.has(o, "optional_when_skipped", isTexts, "ci.optional_when_skipped must be a list of check names")
	if optional := o.Get("optional_when_skipped"); isTexts(optional) {
		for _, name := range list(optional) {
			if !slices.Contains(list(o.Get("required")), name) {
				c.add("ci.optional_when_skipped: %s must be in ci.required too", jsontext.Compact(name))
			}
		}
	}
	c.whole(o, "ci", "timeout_minutes", 1, 240)
}

func (c *checker) deploy(v any) {
	real := keys("command", "verify", "on_merge", "rerun_failed_ci", "rollback", "timeout_minutes")
	given := object(v)
	none := given.Get("none") == true
	required := keys("command", "verify")
	if none {
		required = nil
	}
	o := c.object("deploy", v, append(slices.Clone(real), "none"), required)
	if none {
		for _, key := range real {
			if o.Has(key) {
				c.add("deploy.none can't be combined with deploy.%[1]s; remove deploy.%[1]s (or deploy.none, when the repo has somewhere to deploy)", key)
			}
		}
	} else if o.Has("none") {
		c.add("deploy.none must be true; leave it out for a repo that deploys")
	}
	c.command(o, "command", `deploy.command must be a list of words like ["bin/deploy"]`)
	c.command(o, "rollback", "deploy.rollback must be a list of words, with {sha} for the commit to go back to")
	c.has(o, "on_merge", isWorkflow, "deploy.on_merge must be a workflow file name like deploy.yml")
	c.has(o, "rerun_failed_ci", isBool, "deploy.rerun_failed_ci must be true or false")
	if o.Get("rerun_failed_ci") == true && !none && !o.Has("on_merge") {
		c.add("deploy.rerun_failed_ci needs deploy.on_merge: CI is re-run only while that workflow waits for it")
	}
	c.whole(o, "deploy", "timeout_minutes", 1, 180)
	if !o.Has("verify") {
		return
	}
	verify := c.object("deploy.verify", o.Get("verify"), keys("version_url", "health_url", "pages", "grace_minutes"),
		keys("version_url", "health_url"))
	c.has(verify, "version_url", isHTTPS, "deploy.verify.version_url must be an https:// URL")
	c.has(verify, "health_url", isHTTPS, "deploy.verify.health_url must be an https:// URL")
	c.has(verify, "pages", func(v any) bool { return all(v, isHTTPS) }, "deploy.verify.pages must be a list of https:// URLs")
	c.whole(verify, "deploy.verify", "grace_minutes", 1, 180)
}

// command checks a command of deploy. {sha} is its only placeholder. The words before the first
// one, without the flags at their end, are what the guard blocks, so there must be some.
func (c *checker) command(deploy *jsontext.Object, key, problem string) {
	if !deploy.Has(key) {
		return
	}
	if !isCommand(deploy.Get(key)) {
		c.add("%s", problem)
		return
	}
	c.oneLine("deploy."+key, deploy.Get(key))
	var words []string
	for _, word := range list(deploy.Get(key)) {
		words = append(words, jsontext.Text(word))
	}
	if slices.ContainsFunc(words, func(word string) bool {
		return strings.ContainsAny(strings.ReplaceAll(word, "{sha}", ""), "{}")
	}) {
		c.add("deploy.%s: the only placeholder is {sha}", key)
	}
	first := slices.IndexFunc(words, func(word string) bool { return strings.Contains(word, "{") })
	if first >= 0 && !slices.ContainsFunc(words[:first], func(word string) bool { return !strings.HasPrefix(word, "-") }) {
		c.add("deploy.%s needs words before its {sha}", key)
	}
}

func (c *checker) postDeploy(v any) {
	if !all(v, isCommand) {
		c.add("post_deploy must be a list of commands, each a list of words")
		return
	}
	c.oneLine("post_deploy", list(v)...)
}

// oneLine checks that no word of the commands has a control character: the shell reads the words
// line by line, so one with a newline would run as two, and it can't hold a NUL. The word isn't
// shown, since what is said is one line too.
func (c *checker) oneLine(where string, commands ...any) {
	if slices.ContainsFunc(commands, func(command any) bool {
		return !all(command, func(word any) bool {
			return !strings.ContainsFunc(jsontext.Text(word), unicode.IsControl)
		})
	}) {
		c.add("%s: a word of a command can't have a newline, a tab or another control character", where)
	}
}

func (c *checker) env(v any) {
	o := c.object("env", v, keys("path_prepend", "set"), nil)
	c.has(o, "path_prepend", func(v any) bool { return all(v, isFolder) },
		"env.path_prepend must be a list of folders, each starting with / or ~/, without a :")
	if !o.Has("set") {
		return
	}
	set, ok := o.Get("set").(*jsontext.Object)
	if !ok {
		c.add("env.set must be an object of names and values")
		return
	}
	for _, name := range set.Keys() {
		// What is said never shows a value: it may be a secret.
		switch {
		case !isPlain(name) || !isEnvName(name):
			c.add("env.set: %s must be a name like ANDROID_HOME (A-Z, 0-9, _)", jsontext.Compact(name))
		case name == "PATH":
			c.add("env.set: PATH can't be set; use env.path_prepend")
		case secretName.MatchString(name):
			c.add("env.set: %s looks like a secret, and this file is committed; keep it out", name)
		case reservedName.MatchString(name):
			c.add("env.set: %s is reserved", name)
		}
		if !isPlain(set.Get(name)) {
			c.add("env.set: the value of %s must be one line of text", jsontext.Compact(name))
		}
	}
}

func (c *checker) exclusions(v any) {
	o := c.object("exclusions", v, keys("paths", "labels", "markers", "migrations", "dependabot_major"), nil)
	c.has(o, "paths", isTexts, "exclusions.paths must be a list of path patterns")
	c.has(o, "labels", isTexts, "exclusions.labels must be a list of label names")
	c.has(o, "markers", isTexts, "exclusions.markers must be a list of words")
	c.has(o, "dependabot_major", isBool, "exclusions.dependabot_major must be true or false")
	if !o.Has("migrations") {
		return
	}
	migrations := c.object("exclusions.migrations", o.Get("migrations"), keys("paths", "forbid"), keys("paths"))
	c.has(migrations, "paths", isTexts, "exclusions.migrations.paths must be a list of path patterns")
	c.has(migrations, "forbid", isTexts, "exclusions.migrations.forbid must be a list of words")
}

func (c *checker) guard(v any) {
	o := c.object("guard", v, keys("block"), nil)
	c.has(o, "block", isTexts, "guard.block must be a list of command texts")
}

func (c *checker) notify(v any) {
	known := keys("push", "email_fallback")
	o := c.object("notify", v, known, nil)
	for _, key := range o.Keys() {
		if slices.Contains(known, key) {
			c.has(o, key, isBool, "notify."+key+" must be true or false")
		}
	}
}
