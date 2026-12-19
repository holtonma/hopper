package settings

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

func value(t *testing.T, text string) any {
	t.Helper()
	v, err := jsontext.NewDecoder([]byte(text)).Next()
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return v
}

// example is the valid settings of the tests, with edits: a path such as windows.open and the JSON
// to put there.
func example(t *testing.T, edits ...string) string {
	t.Helper()
	text, err := os.ReadFile("../../../test/fixtures/train/conductor.json")
	if err != nil {
		t.Fatal(err)
	}
	doc := value(t, string(text)).(*jsontext.Object)
	for edit := range slices.Chunk(edits, 2) {
		path := strings.Split(edit[0], ".")
		at := doc
		for _, key := range path[:len(path)-1] {
			at = at.Get(key).(*jsontext.Object)
		}
		at.Set(path[len(path)-1], value(t, edit[1]))
	}
	return jsontext.Compact(doc)
}

func TestValid(t *testing.T) {
	for _, edits := range [][]string{
		nil,
		{"version", "1", "lanes.count", "20", "lanes.reviewer", `"codex\n"`, "lanes.fallback", "[]"},
		{"trains.every_hours", "999999999", "trains.review", "false", "trains.bump_after_failed", "5", "trains.hold_on", `"any"`},
		{"trains.hold_on", `"danger"`},
		{"trains.merge_rules", `{"db/schema.rb": "rails-schema", ".a/..b": "rails-schema"}`},
		{"trains.merge_rules", "{}", "trains.review", "false"},
		{"deploy", `{"none": true}`},
		{"deploy.rerun_failed_ci", "false"},
		{"ci.optional_when_skipped", "[]"},
		{"ci.optional_when_skipped", `["lint"]`},
		{
			"deploy.command", `["gh", "-f", "sha={sha}"]`, "deploy.rollback", `["x", "{sha}{sha}"]`,
			"deploy.on_merge", `"a.yaml"`, "deploy.rerun_failed_ci", "true", "deploy.timeout_minutes", "180", "deploy.verify.grace_minutes", "1",
		},
		{"env", `{"path_prepend": ["~/bin", "/opt/x y"], "set": {"ANDROID_HOME": "~/sdk", "_A1": "", "KEY_FILE": "a=b"}}`},
		{"exclusions", "{}", "guard", "{}", "notify", "{}", "post_deploy", "[]", "setup", "[]", "trains.reuse_checks", "false", "env", "{}", "windows.blackouts", "[]"},
	} {
		if s, problems := Parse(example(t, edits...)); s == nil || problems != nil {
			t.Errorf("%q: %q", edits, problems)
		}
	}
	if s, problems := Parse("\xef\xbb\xbf" + example(t) + "\n\n"); s == nil {
		t.Errorf("with a byte order mark: %q", problems)
	}
}

// Every rule, with all it says. scripts/same-output compared far more inputs with the shell version.
func TestProblems(t *testing.T) {
	const (
		together   = "lanes.reviewers can't be combined with lanes.reviewer or lanes.fallback; use lanes.reviewers alone"
		names      = "lanes.reviewers must be a non-empty list of reviewer names, first choice first"
		command    = `deploy.command must be a list of words like ["bin/deploy"]`
		mergeRules = `trains.merge_rules must be an object of paths and rules, like {"db/schema.rb": "rails-schema"}`
		onePath    = " must be the path of one file in the repo, like db/schema.rb"
	)
	tests := []struct {
		path, value string
		want        []string
	}{
		{"version", "2", []string{"version must be 1"}},
		{"version", `"1"`, []string{"version must be 1"}},
		{"b", "1", []string{`settings: unknown key "b"`}},
		{"lanes", "{\"z\": 1, \"a\": 1}", []string{
			`lanes: unknown key "a"`, `lanes: unknown key "z"`, `lanes: missing "count"`, `lanes: missing "reviewers"`,
		}},
		{"lanes", `{"count": 1, "fallback": ["agy"]}`, []string{`lanes: missing "reviewer"`}},
		{"lanes", `{"count": 1, "reviewers": ["agy"], "reviewer": "agy"}`, []string{together}},
		{"lanes", `{"count": 1, "reviewers": ["agy"], "fallback": []}`, []string{together}},
		{"lanes", `{"count": 1, "reviewers": []}`, []string{names}},
		{"lanes", `{"count": 1, "reviewers": "agy"}`, []string{names}},
		{"lanes", `{"count": 1, "reviewers": ["agy", 5]}`, []string{names}},
		{"lanes", `{"count": 1, "reviewers": ["agy", "gemini", "agy", "agy\n"]}`, []string{
			"lanes: gemini is not a reviewer that rex-pair has; use agy, agy-claude, claude, codex",
			"lanes: the reviewer agy is there more than once; name each reviewer once",
		}},
		{"lanes.fallback", `["agy", "codex"]`, []string{"lanes: the reviewer codex is there more than once; name each reviewer once"}},
		{"lanes.reviewer", `"gpt"`, []string{"lanes: gpt is not a reviewer that rex-pair has; use agy, agy-claude, claude, codex"}},
		{"lanes", "[]", []string{"lanes must be an object"}},
		{"lanes.count", "2.5", []string{
			"lanes.count must be a whole number from 1 to 20", "numbers in the settings must be plain whole numbers of at most 9 digits, like 3 (see line 1)",
		}},
		{"lanes.count", "21", []string{"lanes.count must be a whole number from 1 to 20"}},
		{"lanes.reviewer", `"Codex!"`, []string{"lanes.reviewer must be a reviewer name (a-z, 0-9, -)"}},
		{"lanes.reviewer", `"codex\nagy"`, []string{"lanes.reviewer must be a reviewer name (a-z, 0-9, -)"}},
		{"lanes.fallback", `["agy", 1]`, []string{"lanes.fallback must be a list of reviewer names"}},
		{"trains", `{"cars_per_train": 0, "per_day": 51, "every_hours": 0, "review": 1, "hold_on": "high", "bump_after_failed": 6}`, []string{
			"trains.cars_per_train must be a whole number from 1 to 20", "trains.review must be true or false", `trains.hold_on must be "danger" or "any"`,
			"trains.bump_after_failed must be a whole number from 1 to 5", "trains.per_day must be a whole number from 1 to 50",
			"trains.every_hours must be a number above 0",
		}},
		{"trains.merge_rules", `["db/schema.rb"]`, []string{mergeRules}},
		{"trains.merge_rules", "null", []string{mergeRules}},
		{"trains.merge_rules", `{"/x": "rails-schema", "a/../b": "rails-schema", "": "rails-schema", "a//b": "rails-schema", "./a": "rails-schema", "a/": "rails-schema", "a\nb": "union", "n.md": 1}`, []string{
			`trains.merge_rules: "/x"` + onePath, `trains.merge_rules: "a/../b"` + onePath, `trains.merge_rules: ""` + onePath,
			`trains.merge_rules: "a//b"` + onePath, `trains.merge_rules: "./a"` + onePath, `trains.merge_rules: "a/"` + onePath,
			`trains.merge_rules: "a\nb"` + onePath, `trains.merge_rules: the rule of "a\nb" must be rails-schema`,
			`trains.merge_rules: the rule of "n.md" must be rails-schema`,
		}},
		{"trains", `{"cars_per_train": 1, "per_day": 1, "every_hours": 1, "review": false, "merge_rules": {"a": "rails-schema"}}`, []string{
			"trains.merge_rules needs trains.review: only the train's review reads what the rules merged",
		}},
		{"trains.hold_on", `["any"]`, []string{`trains.hold_on must be "danger" or "any"`}},
		{"windows.timezone", `""`, []string{"windows.timezone must be a time zone name"}},
		{"windows.timezone", `"Mars/Olympus"`, []string{"windows.timezone is not a time zone this machine knows: Mars/Olympus"}},
		{"windows.open", "[]", []string{"windows.open must be a non-empty list"}},
		{"windows.open", `[5, {"days": [["mon"]], "from": "20:00", "to": "08:00"}, {"days": ["mon"], "from": "8", "to": "09:00"}]`, []string{
			"windows.open[0] must be an object",
			"windows.open[1].days must be a non-empty list of mon, tue, wed, thu, fri, sat, sun",
			"windows.open[1]: from must be before to (split an overnight window in two)",
			"windows.open[2]: from and to must be HH:MM",
		}},
		{"windows.open", `[{}]`, []string{
			`windows.open[0]: missing "days"`, `windows.open[0]: missing "from"`, `windows.open[0]: missing "to"`,
		}},
		{"windows.blackouts", "{}", []string{"windows.blackouts must be a list"}},
		{"windows.blackouts", `[{"from": "April 8", "to": "May"}, {"from": "2027-04-08T07:00", "to": "2027-04-08T07:00"}, {"to": 1}]`, []string{
			"windows.blackouts[0]: from and to must be YYYY-MM-DDTHH:MM", "windows.blackouts[1]: from must be before to",
			`windows.blackouts[2]: missing "from"`,
		}},
		{"setup", `[[]]`, []string{`setup must be a list of commands, each a list of words like ["npm", "ci"]`}},
		{"setup", `{}`, []string{`setup must be a list of commands, each a list of words like ["npm", "ci"]`}},
		{"trains.reuse_checks", `"no"`, []string{"trains.reuse_checks must be true or false"}},
		{"tests", `[["make", ""]]`, []string{`tests must be a non-empty list of commands, each a list of words like ["make", "check"]`}},
		{"ci", `{"required": [], "timeout_minutes": 241}`, []string{
			"ci.required must be a non-empty list of check names", "ci.timeout_minutes must be a whole number from 1 to 240",
		}},
		{"deploy", `{"none": true, "timeout_minutes": 5}`, []string{
			"deploy.none can't be combined with deploy.timeout_minutes; remove deploy.timeout_minutes (or deploy.none, when the repo has somewhere to deploy)",
		}},
		{"ci.optional_when_skipped", `"lint"`, []string{"ci.optional_when_skipped must be a list of check names"}},
		{"ci.optional_when_skipped", `["lint", "android"]`, []string{`ci.optional_when_skipped: "android" must be in ci.required too`}},
		{"deploy", `{"none": 1}`, []string{
			`deploy: missing "command"`, `deploy: missing "verify"`, "deploy.none must be true; leave it out for a repo that deploys",
		}},
		{"deploy.command", `"bin/deploy"`, []string{command}},
		{"deploy.command", "[]", []string{command}},
		{"deploy.command", `["-f", "{sha}"]`, []string{"deploy.command needs words before its {sha}"}},
		{"deploy.command", `["x", "{ref}"]`, []string{"deploy.command: the only placeholder is {sha}"}},
		{"deploy.command", `["x", "{ref}\n"]`, []string{
			"deploy.command: a word of a command can't have a newline, a tab or another control character", "deploy.command: the only placeholder is {sha}",
		}},
		{"deploy.command", `["x\n", ""]`, []string{command}},
		{"deploy.rollback", `[""]`, []string{"deploy.rollback must be a list of words, with {sha} for the commit to go back to"}},
		{"deploy.on_merge", `"../x.sh"`, []string{"deploy.on_merge must be a workflow file name like deploy.yml"}},
		{"deploy.rerun_failed_ci", "true", []string{
			"deploy.rerun_failed_ci needs deploy.on_merge: CI is re-run only while that workflow waits for it",
		}},
		{"deploy.rerun_failed_ci", `"yes"`, []string{"deploy.rerun_failed_ci must be true or false"}},
		{"deploy", `{"none": true, "rerun_failed_ci": true}`, []string{
			"deploy.none can't be combined with deploy.rerun_failed_ci; remove deploy.rerun_failed_ci (or deploy.none, when the repo has somewhere to deploy)",
		}},
		{"deploy.verify", `{"version_url": "http://x", "health_url": "https://a\u00a0b", "pages": [1], "grace_minutes": 0}`, []string{
			"deploy.verify.version_url must be an https:// URL", "deploy.verify.health_url must be an https:// URL",
			"deploy.verify.pages must be a list of https:// URLs", "deploy.verify.grace_minutes must be a whole number from 1 to 180",
		}},
		{"post_deploy", `[["git", ""]]`, []string{"post_deploy must be a list of commands, each a list of words"}},
		{"env", `{"path_prepend": ["bin"], "set": []}`, []string{
			"env.path_prepend must be a list of folders, each starting with / or ~/, without a :", "env.set must be an object of names and values",
		}},
		{"env", `{"set": {"lower": "hunter2", "A\n": "x", "PATH": "x", "DEPLOY_TOKEN": "hunter2", "GH_HOST": "x", "B": "hunter2\n"}}`, []string{
			`env.set: "lower" must be a name like ANDROID_HOME (A-Z, 0-9, _)`, `env.set: "A\n" must be a name like ANDROID_HOME (A-Z, 0-9, _)`,
			"env.set: PATH can't be set; use env.path_prepend",
			"env.set: DEPLOY_TOKEN looks like a secret, and this file is committed; keep it out",
			"env.set: GH_HOST is reserved", `env.set: the value of "B" must be one line of text`,
		}},
		{"exclusions", `{"paths": "x", "labels": [1], "markers": [""], "dependabot_major": 1, "migrations": {"paths": 1, "forbid": 1}}`, []string{
			"exclusions.paths must be a list of path patterns", "exclusions.labels must be a list of label names",
			"exclusions.markers must be a list of words", "exclusions.dependabot_major must be true or false",
			"exclusions.migrations.paths must be a list of path patterns", "exclusions.migrations.forbid must be a list of words",
		}},
		{"guard.block", `[""]`, []string{"guard.block must be a list of command texts"}},
		{"notify", `{"push": "yes", "x": 1}`, []string{`notify: unknown key "x"`, "notify.push must be true or false"}},
	}
	for _, tt := range tests {
		s, problems := Parse(example(t, tt.path, tt.value))
		if s != nil || !slices.Equal(problems, tt.want) {
			t.Errorf("%s = %s:\n%q, want\n%q", tt.path, tt.value, problems, tt.want)
		}
	}
}

func TestNotSettings(t *testing.T) {
	for text, want := range map[string]string{
		"": "the settings are not valid JSON", "{nope": "the settings are not valid JSON", "null": "the settings are not valid JSON",
		"false": "the settings are not valid JSON", "{} {}": "the settings are not valid JSON", "{} x": "the settings are not valid JSON",
		"[1]": "the settings must be a JSON object", "true": "the settings must be a JSON object",
	} {
		if s, problems := Parse(text); s != nil || !slices.Equal(problems, []string{want}) {
			t.Errorf("%q: %q", text, problems)
		}
	}
	for text, half := range map[string]bool{
		`{"a": "\ud83d"}`: true, `{"a": "\uD83D x"}`: true, `{"a": "\ud83d\u0041"}`: true, `{"a": "\ud83d\n"}`: true, `{"\ud83d": 1}`: true,
		`{"a": "\ud83d\ude00"}`: false, `{"a": "\\ud83d"}`: false, `{"a": "\ude00"}`: false, `{"a": "\u00e9\\\""}`: false,
	} {
		_, problems := Parse(text)
		if got := slices.Equal(problems, []string{"the settings are not valid JSON"}); got != half {
			t.Errorf("%s: %q", text, problems)
		}
	}
	for _, text := range []string{`\`, `\u`, `\ud83d`, `\uzzzz`} { // not JSON, and cut short
		if _, problems := Parse(text); len(problems) != 1 {
			t.Errorf("%s: %q", text, problems)
		}
	}
	if _, problems := Parse("{}"); len(problems) != 8 {
		t.Errorf("nothing at all: %q", problems)
	}
	if _, problems := Parse(example(t, "windows", "5")); !slices.Equal(problems, []string{"windows must be an object"}) {
		t.Errorf("windows of another type: %q", problems)
	}
}

// The odd inputs that the shell's gate must answer in the same way: test/unit/train_odd_settings.bats
// gives it the same table.
func TestOddSettings(t *testing.T) {
	read := func(file string) string {
		text, err := os.ReadFile("../../../test/fixtures/train/" + file)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	var rows []struct {
		Name, Find, Put, Needs string
		Want                   []string
	}
	if err := json.Unmarshal([]byte(read("odd-settings.json")), &rows); err != nil || len(rows) == 0 {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	for _, row := range rows {
		if row.Needs != "" {
			if _, err := os.Stat(row.Needs); err != nil {
				continue
			}
		}
		text := row.Put
		if row.Find != "" {
			base := read("conductor.json")
			if n := strings.Count(base, row.Find); n != 1 {
				t.Fatalf("%s: the text to replace is there %d times", row.Name, n)
			}
			text = strings.Replace(base, row.Find, row.Put, 1)
		}
		if s, problems := Parse(text); !slices.Equal(problems, row.Want) || (s == nil) != (len(row.Want) > 0) {
			t.Errorf("%s: %q, want %q", row.Name, problems, row.Want)
		}
	}
}

// Texts that are cut off must neither panic nor hide what comes before the cut.
func TestScanCutOff(t *testing.T) {
	for _, tt := range []struct {
		text    string
		oddLine int
		deep    bool
	}{
		{`"`, 0, false}, {`"a\`, 0, false}, {`"a\"`, 0, false}, {`[3.0`, 1, false}, {"\n\n3.0 \"x", 3, false},
		{`-`, 1, false}, {`[[`, 0, false}, {strings.Repeat("[", maxDepth+1), 0, true},
	} {
		if deep, oddLine := scan(tt.text); deep != tt.deep || oddLine != tt.oddLine {
			t.Errorf("%q: %v, line %d", tt.text, deep, oddLine)
		}
	}
}

func parsed(t *testing.T, edits ...string) *Settings {
	t.Helper()
	s, problems := Parse(example(t, edits...))
	if s == nil {
		t.Fatalf("%q: %q", edits, problems)
	}
	return s
}

func TestBlock(t *testing.T) {
	for _, test := range []struct{ deploy, guard, want string }{
		{`{"none": true}`, `{}`, ""},
		{`{"none": true}`, `{"block": ["kamal  deploy", "a\u0000b", "two\nlines", "last\u0000\n\n"]}`, "kamal  deploy\nab\ntwo\nlines\nlast"},
		{
			`{"command": ["gh", "run", "d.yml", "-R", "o/app", "-f", "sha={sha}"], "rollback": ["bin/back", "--to", "{sha}", "now"], "verify": VERIFY}`,
			`{"block": ["x"]}`, "gh run d.yml -R o/app\nbin/back\nx",
		},
		{`{"command": ["bin/deploy", "--now", "-x"], "verify": VERIFY}`, `{}`, "bin/deploy"},
	} {
		deploy := strings.Replace(test.deploy, "VERIFY", `{"version_url": "https://a.b/v", "health_url": "https://a.b/h"}`, 1)
		if got := parsed(t, "deploy", deploy, "guard", test.guard).Block(); got != test.want {
			t.Errorf("%s, %s: got %q, want %q", test.deploy, test.guard, got, test.want)
		}
	}
}

func TestLanes(t *testing.T) {
	for _, test := range []struct{ lanes, reviewers, resolved string }{
		{
			`{"count": 5, "reviewer": "codex", "fallback": ["agy", "claude"]}`, "codex agy claude",
			`{"count":5,"reviewer":"codex","fallback":["agy","claude"],"reviewers":["codex","agy","claude"]}`,
		},
		{
			`{"count": 5, "reviewers": ["codex\n", "agy", "claude"]}`, "codex agy claude",
			`{"count":5,"reviewers":["codex","agy","claude"],"reviewer":"codex","fallback":["agy","claude"]}`,
		},
		{`{"count": 5, "reviewer": "agy-claude"}`, "agy-claude", `{"count":5,"reviewer":"agy-claude","reviewers":["agy-claude"],"fallback":[]}`},
	} {
		s := parsed(t, "lanes", test.lanes, "why", `[12, "\u00e9"]`)
		if l := s.Lanes(); l.Count != "5" || strings.Join(l.Reviewers, " ") != test.reviewers {
			t.Errorf("%s: got %+v", test.lanes, l)
		}
		before := jsontext.Compact(s.doc)
		if got := jsontext.Compact(s.Resolved().Get("lanes")); got != test.resolved {
			t.Errorf("%s: got %s", test.lanes, got)
		}
		if jsontext.Compact(s.doc) != before {
			t.Errorf("%s: Resolved changed the settings", test.lanes)
		}
		if jsontext.Compact(s.Resolved().Get("why")) != `[12,"é"]` || !slices.Equal(s.Resolved().Keys(), s.doc.Keys()) {
			t.Error("the other settings stay as they were written")
		}
	}
}

func TestWindow(t *testing.T) {
	const wholeWednesday = `[{"days": ["wed"], "from": "00:00", "to": "24:00"}]`
	const sundayNight = `[{"days": ["sun"], "from": "01:30", "to": "03:00"}]`
	tests := []struct {
		at    int64
		edits []string
		want  string
	}{
		{1799247600, nil, "open"},
		{1799240399, nil, "closed: outside the deploy windows (wed 07:59 America/New_York)"},
		{1799240400, nil, "open"},
		{1799283600, nil, "closed: outside the deploy windows (wed 20:00 America/New_York)"},
		{1799506800, nil, "closed: outside the deploy windows (sat 10:00 America/New_York)"},
		{1807279200, nil, "closed: blackout (Masters) until 2027-04-11T20:00 America/New_York"},
		{1807488000, nil, "closed: outside the deploy windows (sun 20:00 America/New_York)"},
		{1799297999, []string{"windows.open", wholeWednesday}, "open"},
		// 01:59 EST is followed by 03:00 EDT.
		{1805007599, []string{"windows.open", sundayNight}, "open"},
		{1805007600, []string{"windows.open", sundayNight}, "closed: outside the deploy windows (sun 03:00 America/New_York)"},
		// 01:59 EDT is followed by 01:00 EST: that hour is there twice.
		{1825565340, []string{"windows.open", sundayNight}, "closed: outside the deploy windows (sun 01:29 America/New_York)"},
		{1825565400, []string{"windows.open", sundayNight}, "open"},
		{1825569000, []string{"windows.open", sundayNight}, "open"},
		{1825574400, []string{"windows.open", sundayNight}, "closed: outside the deploy windows (sun 03:00 America/New_York)"},
		{1799247600, []string{"windows.blackouts", `[{"from": "2027-01-06T10:00", "to": "2027-01-06T10:01"}]`}, "closed: blackout until 2027-01-06T10:01 America/New_York"},
		{1799247600, []string{"windows.blackouts", `[{"from": "2027-01-06T10:00", "to": "2027-01-06T10:01", "why": false}]`}, "closed: blackout until 2027-01-06T10:01 America/New_York"},
		{1799247600, []string{"windows.blackouts", `[{"from": "2027-01-06T10:00", "to": "2027-01-06T10:01", "why": [1]}]`}, "closed: blackout ([1]) until 2027-01-06T10:01 America/New_York"},
		{1799247660, []string{"windows.blackouts", `[{"from": "2027-01-06T10:00", "to": "2027-01-06T10:01"}]`}, "open"},
	}
	for _, tt := range tests {
		if got := parsed(t, tt.edits...).Window(time.Unix(tt.at, 0)).String(); got != tt.want {
			t.Errorf("at %d with %q: %s, want %s", tt.at, tt.edits, got, tt.want)
		}
	}
}

func TestCached(t *testing.T) {
	for _, text := range []string{"", "nope", "[]", "null", "{}", `{"windows":{"timezone":""}}`, `{"windows":{"timezone":5}}`} {
		if _, err := Cached(text); !errors.Is(err, ErrNoZone) {
			t.Errorf("Cached(%s) = %v", text, err)
		}
	}
	if _, err := Cached(`{"windows":{"timezone":"No/Where"}}`); !errors.Is(err, ErrUnknownZone) {
		t.Errorf("an unknown zone: %v", err)
	}
	// A key that only a newer hopper knows doesn't matter.
	s, err := Cached(`{"newer":1,"windows":{"timezone":"Asia/Kolkata"},"trains":{"per_day":4}}`)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := s.PerDay(); !ok || n != 4 || s.Zone().String() != "Asia/Kolkata" {
		t.Errorf("per day %d, %v in %s", n, ok, s.Zone())
	}
	for _, text := range []string{`{"windows":{"timezone":"UTC"}}`, `{"windows":{"timezone":"UTC"},"trains":{"per_day":"many"}}`} {
		if s, err = Cached(text); err != nil {
			t.Fatal(err)
		}
		if n, ok := s.PerDay(); ok {
			t.Errorf("%s has %d a day", text, n)
		}
	}
}
