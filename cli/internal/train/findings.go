package train

import (
	"cmp"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// What a train's review holds the train for, and what becomes of the rest (#171): depart keeps the findings of the
// reviews it accepted in the train's state, and hopper train followups (followups.go) files each as one issue after
// the train shipped. They were review_findings and keep_findings in lib/hopper/cmd_followups.sh, a jq program; this
// gives what it gave (testdata/findings has its answers). Review text is data.

// ws is jq's \s: Oniguruma's matches every Unicode space, where Go's matches only ASCII ones.
const ws = `\t\n\v\f\r \x{85}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}`

// re compiles a pattern written with \s and \S as jq means them.
// Inside a class, \s stands for the spaces alone (no \S is written inside one).
func re(pattern string) *regexp.Regexp {
	var b strings.Builder
	class := false
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch {
		case c == '\\' && i+1 < len(pattern):
			switch next := pattern[i+1]; {
			case next == 's' && class:
				b.WriteString(ws)
			case next == 's':
				b.WriteString("[" + ws + "]")
			case next == 'S':
				b.WriteString("[^" + ws + "]")
			default:
				b.WriteByte(c)
				b.WriteByte(next)
			}
			i++
			continue
		case c == '[' && !class:
			class = true
		case c == ']' && class:
			class = false
		}
		b.WriteByte(c)
	}
	return regexp.MustCompile(b.String())
}

var (
	fenceLine   = re("^(?i)\\s*(?:[-*>]\\s+)*(`{3,}|~{3,})(.*)$")
	nonSpace    = re(`\S`)
	startSpace  = re(`^\s`)
	startText   = re(`^\S`)
	headline    = re("^(?i)(?:#+\\s+)?(?:\\*\\*)?(?:(?:[0-9]+[.)]|[-*])\\s+)?(?:\\*\\*)?(high|medium|low)((?:\\s*(?::|/|\\)|\\]|\\*|,|\\(|—|–)|\\s+-\\s).*)$")
	titleStart  = re(`^[\s:/)\]*,—–-]+`)
	endSpace    = re(`\s+$`)
	verdictLine = re(`^VERDICT: (?:SHIP|HOLD)\s*$`)
	blanks      = re("[\\s.*_`]+")
	// A reference to an issue or a pull request, without jq's look behind and ahead (refOK does those).
	refCore = regexp.MustCompile(`^(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)#|#|github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/(?:pull|issues)/)([0-9]+)`)
	// A place in a file, such as lib/a.sh:12 or x.go#L5-L9, without jq's look behind (placeOK does that).
	placeCore = regexp.MustCompile(`^[A-Za-z0-9_.~@+/-]*[A-Za-z0-9_](?::|#L)[0-9]+(?:[–-]L?[0-9]+)?(?:, ?[0-9]+(?:[–-][0-9]+)?)*`)
	placePath = regexp.MustCompile(`^[^:#]*[./]`)
	dashL     = regexp.MustCompile(`([–-])L`)
	sameRef   = re(`\s*\([a-z0-9_./-]*#[0-9]+\)\s*$`)
	notWord   = regexp.MustCompile(`[^a-z0-9]+`)
)

// wordByte is [A-Za-z0-9_].
func wordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// placeByte is [A-Za-z0-9_.~@+/-].
func placeByte(b byte) bool { return wordByte(b) || strings.IndexByte(".~@+/-", b) >= 0 }

// cleanText drops control characters and those that change the direction of text, keeping tabs and line ends.
func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 32 || r == 9 || r == 10) && (r < 127 || r > 159) && (r < 8234 || r > 8238) && (r < 8294 || r > 8297) {
			return r
		}
		return -1
	}, s)
}

// swap replaces every old with new, unless old is shorter than 2 characters.
func swap(s, old, new string) string {
	if utf8.RuneCountInString(old) < 2 {
		return s
	}
	return strings.ReplaceAll(s, old, new)
}

// cut is jq's .[:n] on a string: its first n characters.
func cut(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// fencedLines returns which lines are inside code fences. A fence that never closes is none: another opening line
// of its kind, or the end of the review, gives it up.
func fencedLines(lines []string) map[int]bool {
	inside := map[int]bool{}
	open, mark := -1, ""
	for i, l := range lines {
		m := fenceLine.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		f, rest := m[1], m[2]
		info := nonSpace.MatchString(rest)
		alike := open >= 0 && f[:1] == mark[:1] && len(f) >= len(mark)
		switch {
		case alike && !info:
			for j := open; j <= i; j++ {
				inside[j] = true
			}
			open = -1
		case (open < 0 || info && alike) && (f[:1] == "~" || !strings.Contains(rest, "`")):
			open, mark = i, f
		}
	}
	return inside
}

// placeholder says whether a title says there is nothing.
func placeholder(title string) bool {
	t := blanks.ReplaceAllString(jsontext.Lower(title), " ")
	t = strings.TrimPrefix(t, " ")
	t = strings.TrimSuffix(t, " ")
	return slices.Contains([]string{"", "none", "none found", "nothing", "no findings", "no issues", "n/a"}, t)
}

// findingHead is a finding's first line read: nil when the line doesn't start one.
type findingHead struct{ severity, title string }

func readHeadline(l string) *findingHead {
	m := headline.FindStringSubmatch(l)
	if m == nil {
		return nil
	}
	sev := jsontext.Lower(m[1])
	title := strings.ReplaceAll(strings.ReplaceAll(m[2], "**", ""), "\t", " ")
	title = endSpace.ReplaceAllString(titleStart.ReplaceAllString(title, ""), "")
	return &findingHead{severity: strings.ToUpper(sev[:1]) + sev[1:], title: title}
}

// refWindow is how far from where it starts a ref is looked for. Only a car's ref counts (carsOf), and none is
// longer: GitHub's names are 39 and 100 characters at most. It keeps a long review from taking time that grows with
// its length squared, as the lock is held meanwhile (codex's diff audit 1 of review hopper-hopper-345-2).
const refWindow = 256

// refsIn returns the issues and pull requests that a finding names, as owner/repo#N, lower case.
func refsIn(full, repo string) []string {
	var refs []string
	// runEnd[i] is where the run of name bytes ([A-Za-z0-9_.-]) that starts at i ends: i when there is none.
	runEnd := make([]int, len(full)+1)
	runEnd[len(full)] = len(full)
	for i := len(full) - 1; i >= 0; i-- {
		if runEnd[i] = i; nameByte(full[i]) {
			runEnd[i] = runEnd[i+1]
		}
	}
	for p := 0; p < len(full); {
		if p > 0 && wordByte(full[p-1]) || !refAt(full, p, runEnd) { // the cheap tests first
			p++
			continue
		}
		m := refCore.FindStringSubmatchIndex(full[p:min(p+refWindow, len(full))])
		if m == nil || p+m[1] < len(full) && wordByte(full[p+m[1]]) {
			p++
			continue
		}
		owner := repo
		if m[2] >= 0 {
			owner = full[p+m[2] : p+m[3]]
		} else if m[4] >= 0 {
			owner = full[p+m[4] : p+m[5]]
		}
		refs = append(refs, jsontext.Lower(owner)+"#"+full[p+m[6]:p+m[7]])
		p += m[1]
	}
	return refs
}

// nameByte is a byte of an owner's or a repo's name, as refCore has them.
func nameByte(b byte) bool { return wordByte(b) || b == '.' || b == '-' }

// refAt says whether refCore could match at p, without running it: "#", "github.com/", or owner/name followed by
// "#". The names have no "/" in them, so each runs to the first byte that isn't a name byte. Without it, a long run
// of "a." had the regexp tried after each dot (codex's diff audit 1, and CI on macOS, of review hopper-hopper-345-2).
func refAt(full string, p int, runEnd []int) bool {
	if full[p] == '#' || strings.HasPrefix(full[p:], "github.com/") {
		return true
	}
	owner := runEnd[p]
	if owner == p || owner >= len(full) || full[owner] != '/' {
		return false
	}
	name := runEnd[owner+1]
	return name > owner+1 && name < len(full) && full[name] == '#'
}

// placesIn returns the places in files that a finding names, each once, at most 10.
func placesIn(full string) []any {
	places := []any{}
	// The look behind comes first: within a run of the bytes a place is made of, only its start is matched, so the
	// time grows with the text's length, not with its square.
	for p := 0; p < len(full) && len(places) < 10; {
		if p > 0 && placeByte(full[p-1]) {
			p++
			continue
		}
		m := placeCore.FindStringIndex(full[p:])
		if m == nil {
			p++
			continue
		}
		place := full[p : p+m[1]]
		p += m[1]
		if !placePath.MatchString(place) || strings.HasPrefix(place, "//") {
			continue
		}
		place = dashL.ReplaceAllString(strings.Replace(place, "#L", ":", 1), "$1")
		if !slices.Contains(places, any(place)) {
			places = append(places, place)
		}
	}
	return places[:min(len(places), 10)]
}

// namesWhole says whether text names path as a whole: not as part of a longer name.
func namesWhole(text, path string) bool {
	parts := strings.Split(text, path)
	for i := 1; i < len(parts); i++ {
		before, after := parts[i-1], parts[i]
		last, _ := utf8.DecodeLastRuneInString(before)
		if before != "" && last < utf8.RuneSelf && (wordByte(byte(last)) || strings.ContainsRune("./-", last)) {
			continue
		}
		if after != "" && (wordByte(after[0]) || after[0] == '/' || after[0] == '-' ||
			len(after) > 1 && after[0] == '.' && (wordByte(after[1]) && after[1] != '_')) {
			continue
		}
		return true
	}
	return false
}

// carsOf returns the cars a finding is about: the only one, else those it names, else those whose files it names.
func carsOf(cars []*jsontext.Object, full string, refs []string) []any {
	if len(cars) == 1 {
		return []any{cars[0].Get("pr")}
	}
	named := []any{}
	for _, c := range cars {
		for _, key := range []string{"pr", "item"} {
			if v, ok := c.Get(key).(string); ok && slices.Contains(refs, jsontext.Lower(v)) {
				named = append(named, c.Get("pr"))
				break
			}
		}
	}
	if len(named) > 0 {
		return named
	}
	for _, c := range cars {
		files, _ := c.Get("files").([]any)
	file:
		for _, f := range files {
			o, ok := f.(*jsontext.Object)
			if !ok {
				continue
			}
			for _, key := range []string{"path", "previous"} {
				if path, ok := o.Get(key).(string); ok && namesWhole(full, path) {
					named = append(named, c.Get("pr"))
					break file
				}
			}
		}
	}
	return named
}

// reviewFindings returns the findings of one review, keyed review.1, review.2 and so on. A headline is what
// rex-pair counts as one (FINDING_RE in its view.sh). home is $HOME, which an issue mustn't show.
func reviewFindings(review string, text []byte, state *jsontext.Object, home string) []any {
	wt := text0(state, "worktree")
	repo := jsontext.Lower(text0(state, "repo"))
	var cars []*jsontext.Object
	list, _ := state.Get("cars").([]any)
	for _, c := range list {
		if o, ok := c.(*jsontext.Object); ok {
			cars = append(cars, o)
		}
	}
	s := cleanText(string(jsontext.Clean(text)))
	// Issues may be public: no folders of this machine. The release folder is often under $HOME.
	if wt != "" {
		s = swap(swap(s, wt+"/", ""), wt, ".")
	}
	s = swap(swap(s, home, "~"), "file://", "")
	lines := strings.Split(s, "\n")
	fenced := fencedLines(lines)

	type finding struct {
		findingHead
		lines    []string
		indented *bool
	}
	var all []*finding
	on := false
	for i, l := range lines {
		var h *findingHead
		if !fenced[i] {
			h = readHeadline(l)
		}
		switch {
		case h != nil:
			on = !placeholder(h.title)
			if on {
				all = append(all, &finding{findingHead: *h, lines: []string{l}})
			}
		case !on:
		case !fenced[i] && verdictLine.MatchString(l):
			on = false
		case !fenced[i] && all[len(all)-1].indented != nil && *all[len(all)-1].indented && startText.MatchString(l):
			on = false
		default:
			f := all[len(all)-1]
			f.lines = append(f.lines, l)
			if f.indented == nil && nonSpace.MatchString(l) {
				indented := startSpace.MatchString(l)
				f.indented = &indented
			}
		}
	}
	out := []any{}
	for k, f := range all {
		full := endSpace.ReplaceAllString(strings.Join(f.lines, "\n"), "")
		title := f.title
		if utf8.RuneCountInString(title) > 200 {
			title = cut(title, 199) + "…"
		}
		body := full
		if utf8.RuneCountInString(body) > 10000 {
			body = cut(body, 10000) + "\n[cut here: the review says more]"
		}
		var o jsontext.Object
		o.Set("key", review+"."+itoa(k+1))
		o.Set("severity", f.severity)
		o.Set("title", title)
		o.Set("text", body)
		o.Set("where", placesIn(full))
		o.Set("cars", carsOf(cars, full, refsIn(full, repo)))
		out = append(out, &o)
	}
	return out
}

// text0 is a string of an object, or "".
func text0(o *jsontext.Object, key string) string {
	s, _ := o.Get(key).(string)
	return s
}

// sameTitle is what two titles that say the same have in common.
func sameTitle(title string) string {
	s := sameRef.ReplaceAllString(jsontext.Lower(title), "")
	s = notWord.ReplaceAllString(s, " ")
	return strings.TrimSuffix(strings.TrimPrefix(s, " "), " ")
}

func findingID(f any) string {
	title := text0(f.(*jsontext.Object), "title")
	if s := sameTitle(title); s != "" {
		return s
	}
	return title
}

// latestStatusFile is latest_status: the path of the highest-numbered KIND-N.status.json in dir, or "".
func latestStatusFile(dir, kind string) string {
	name := regexp.MustCompile(`^` + kind + `-([0-9]+)\.status\.json$`)
	best, file := -1, ""
	entries, _ := os.ReadDir(dir) // none: no record
	for _, entry := range entries {
		m := name.FindStringSubmatch(entry.Name())
		if m == nil || !trainstate.IsFile(dir+"/"+entry.Name()) {
			continue
		}
		if n, err := strconv.Atoi(m[1]); err == nil && n > best && n > 0 {
			best, file = n, dir+"/"+entry.Name()
		}
	}
	return file
}

// findingsOf reads the findings of a review's last plan round and last diff audit, the later ones winning over
// earlier ones that say the same, sorted High, Medium, Low. A review file that can't be read is a note on stderr.
func findingsOf(dir string, state *jsontext.Object, home string, note func(string)) []any {
	all := []any{}
	for _, kind := range []string{"round", "diff"} {
		f := strings.TrimSuffix(latestStatusFile(dir, kind), ".status.json") + ".review.md"
		key := strings.TrimSuffix(f[strings.LastIndexByte(f, '/')+1:], ".review.md")
		// Only a regular file is opened, as [ -f ] && [ -r ] did: a pipe there would wait for a writer.
		var text []byte
		err := errors.New("not a regular file")
		if trainstate.IsFile(f) {
			text, err = os.ReadFile(f)
		}
		if err != nil || state.Get("repo") == nil {
			note("couldn't read the findings in " + f + "; look there for any to follow up.")
			continue
		}
		found := reviewFindings(key, text, state, home)
		ids := []string{}
		for _, n := range found {
			ids = append(ids, findingID(n))
		}
		all = slices.DeleteFunc(all, func(f any) bool { return slices.Contains(ids, findingID(f)) })
		all = append(all, found...)
	}
	rank := map[string]int{"High": 0, "Medium": 1, "Low": 2}
	slices.SortStableFunc(all, func(x, y any) int {
		return cmp.Compare(rank[text0(x.(*jsontext.Object), "severity")], rank[text0(y.(*jsontext.Object), "severity")])
	})
	return all
}
