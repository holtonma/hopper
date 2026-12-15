package guard

import (
	"context"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/gh"
)

// What the guard says when it blocks.
const (
	sayOwner     = "only the owner restarts, enables or disables release trains; ask them to run it."
	sayAlone     = "hopper train depart must run on its own, exactly as hopper train depart [flags]."
	sayTrains    = "hopper's trains folder is the owner's; stop departures with hopper train stop instead."
	sayRecords   = "rex-pair's review records are written only by rex-pair."
	sayRefs      = "remote-tracking refs are left to git fetch."
	sayQuoting   = "the release-train guard couldn't read this command's quoting; ask the owner."
	sayDeep      = "that command nests too deeply for the release-train guard; ask the owner."
	sayProgram   = "the release-train guard can't tell which program this runs; write its name out."
	sayText      = "the release-train guard can't tell which commands this runs; write them out."
	sayTrainWhat = "the release-train guard can't tell which hopper train command this is; write it out."
)

// The forms that are allowed whole: on one line, with no character that a shell acts on.
var (
	departAlone = regexp.MustCompile(`^([A-Za-z0-9._/~-]*/)?hopper[ \t]+train[ \t]+depart([ \t]+[A-Za-z0-9._/#:=,-]+)*$`)
	trainsFine  = regexp.MustCompile(`^([A-Za-z0-9._/~-]*/)?hopper[ \t]+train[ \t]+(stop|check|validate)([ \t]+([A-Za-z0-9._/#:=,-]+|'[^']*'|"[^"$` + "`" + `\\]*"))*$`)
)

// checker checks the command line of one hook call.
type checker struct {
	ctx context.Context
	registry
	folders
	// suspect says that the text mentions something the rules are about. What can't be read is then
	// refused; otherwise it is left alone.
	suspect bool
	// changed is what the commands checked so far change for the ones after them.
	changed changes
	// failed is the first thing that went wrong while asking git. It refuses the command.
	failed error
	// github says which workflow a run belongs to; runs are its answers so far, "" for none.
	github *gh.Client
	runs   map[string]string
}

// scope is where a command line runs.
type scope struct {
	dir      string // "" when unknown
	sent     bool   // typed into another pane
	captured bool   // inside $(...) or the like, so not on its own
	depth    int
	assigned map[string]bool
	// values are what the command line gives its variables, and followed those that have one of these here.
	values   values
	followed map[string]bool
	// guess says that the commands may not run in dir, and that they are also checked where they do.
	guess bool
	// What a shell here may read: stdin when that is certain. Otherwise a text can reach it through a
	// block, a function, exec, another descriptor or another shell, so all texts in the command count,
	// and fed says that another command's output may reach it too.
	stdin *word
	texts []word
	fed   bool
}

// check returns why a command line is refused, or "".
func (c *checker) check(text string, sc scope) string {
	if sc.depth++; sc.depth > 4 {
		return sayDeep
	}
	trimmed := strings.TrimSpace(text)
	if !sc.captured && departAlone.MatchString(trimmed) {
		return ""
	}
	if block := c.blockIn(text); block != "" {
		return sayDeploy(block)
	}
	scripts := parse(text, c.home, c.state, sc.assigned)
	if len(scripts) == 0 && c.suspect {
		return sayQuoting
	}
	before, after := c.changed, c.changed
	for _, s := range scripts {
		c.changed = before
		if why := c.checkScript(s, text, trainsFine.MatchString(trimmed), sc); why != "" {
			return why
		}
		after = after.and(c.changed)
	}
	c.changed = after
	return ""
}

func sayDeploy(block string) string {
	return "deploys of release-train repos go only through hopper train depart (" + block + ")."
}

// step is one simple command with the programs it runs.
type step struct {
	command
	calls []call
}

func (c *checker) checkScript(s *script, text string, trainsCommand bool, sc scope) string {
	sc.assigned, sc.values = merged(sc.assigned, s.assigned), sc.values.and(s.values)
	sc.texts, sc.fed = slices.Concat(sc.texts, s.texts), sc.fed || s.fed
	steps := make([]step, len(s.commands))
	for i, cmd := range s.commands {
		steps[i] = step{command: cmd, calls: resolveCalls(cmd.words, cmd.assigns)}
	}
	low := strings.ToLower(text)
	for _, st := range steps {
		if why := c.checkProgram(st); why != "" {
			return why
		}
	}
	if strings.Contains(low, "refs/remotes/") && slices.ContainsFunc(s.words, func(w word) bool {
		return w.text == "update-ref" || w.text == "symbolic-ref"
	}) {
		return sayRefs
	}
	before, after := c.changed, c.changed
	for _, where := range c.places(s, steps, sc.dir) {
		there := sc
		there.dir, there.guess = where.dir, sc.guess || where.guess
		c.changed = before
		if why := c.checkIn(s, steps, text, trainsCommand, there); why != "" {
			return why
		}
		after = after.and(c.changed)
	}
	c.changed = after
	return ""
}

// checkIn checks a script in the folder of sc.
func (c *checker) checkIn(s *script, steps []step, text string, trainsCommand bool, sc scope) string {
	low := strings.ToLower(text)
	if !trainsCommand {
		if why := c.checkTrains(s, low, sc.dir); why != "" {
			return why
		}
	}
	if c.namesRecords(s, low, sc.dir) && slices.ContainsFunc(steps, func(st step) bool { return c.writesRecords(st, sc.dir) }) {
		return sayRecords
	}
	follow := startFollowing(s, steps, sc.followed)
	// Each $(...) is checked just before its command, because it runs then.
	subs := s.subs
	checkSubs := func(all bool, end uint) string {
		for len(subs) > 0 && (all || subs[0].at < end) {
			inner := sc
			inner.captured, inner.followed = true, follow.sure
			if why := c.check(subs[0].text, inner); why != "" {
				return why
			}
			subs = subs[1:]
		}
		return ""
	}
	for _, st := range steps {
		if why := checkSubs(false, st.end); why != "" {
			return why
		}
		there := sc
		there.stdin, there.followed = st.stdin, follow.at(st)
		for _, one := range st.calls {
			if why := c.checkCall(one, text, there); why != "" {
				return why
			}
		}
		follow.note(st, s.either)
	}
	if why := checkSubs(true, 0); why != "" {
		return why
	}
	if sc.sent { // an interactive zsh runs what follows a #
		for _, comment := range s.comments {
			sc.followed = nil
			if why := c.check(comment, sc); why != "" {
				return why
			}
		}
	}
	return ""
}

func merged(a, b map[string]bool) map[string]bool {
	both := map[string]bool{}
	maps.Copy(both, a)
	maps.Copy(both, b)
	return both
}

// checkProgram is about which programs run: the owner's commands, deploys written another way, and
// programs that can't be told.
func (c *checker) checkProgram(st step) string {
	if block := c.blockIn(join(st.words)); block != "" {
		return sayDeploy(block)
	}
	for _, one := range st.calls {
		if one.name == "" && !one.guess && c.suspect && c.any() {
			return sayProgram
		}
		if !one.is("hopper", "hopper-cli") {
			continue
		}
		if one.unsure(0) && c.suspect {
			return sayTrainWhat
		}
		if one.arg(0) != "train" {
			continue
		}
		if one.unsure(1) {
			return sayTrainWhat
		}
		switch one.arg(1) {
		case "start", "enable", "disable":
			return sayOwner
		case "depart":
			return sayAlone
		}
	}
	return ""
}

// folder is where the commands run: the session's folder, or the one of a single leading cd DIR &&.
// Any other change of folder makes it unknown.
func (c *checker) folder(steps []step, compound bool, dir string) string {
	if dir == "" || compound {
		return ""
	}
	first := 0
	if len(steps) > 1 && !steps[0].negated && steps[1].before == "&&" && runs(steps[0], "cd") {
		to, ok := c.cdTarget(steps[0], dir)
		if !ok {
			return ""
		}
		dir = enter(to)
		first = 1
	}
	for _, st := range steps[first:] {
		if changesFolder(st) || st.before == ";" || st.before == "&" && first == 1 {
			return ""
		}
	}
	return dir
}

// place is a folder that commands may run in. guess says that they may not, and that another place is
// where they do.
type place struct {
	dir   string
	guess bool
}

// places are the folders to check a script in, one after another. The first is the only one that counted
// before the others were added (#263), and they can only refuse more: "" refuses targets that can't be
// told, and a known folder shows its git settings and its links. At least one is no guess.
func (c *checker) places(s *script, steps []step, dir string) []place {
	certain := c.folder(steps, s.compound, dir)
	if dir == "" {
		return []place{{}}
	}
	first, settled := 0, true
	var entered []string
	if len(steps) > 0 && steps[0].before == "" && !steps[0].nested && !steps[0].negated && runs(steps[0], "cd") {
		first = 1
		if to, ok := c.cdTarget(steps[0], dir); ok {
			// The shell takes .. off the path's text; folder asks the system.
			entered = []string{enter(filepath.Clean(to)), enter(to)}
			entered = slices.Compact(slices.DeleteFunc(entered, func(dir string) bool { return dir == "" }))
		}
		settled = len(entered) > 0 && !s.background
	}
	settled = settled && !slices.ContainsFunc(steps[first:], changesFolder)
	found := []place{{dir: certain, guess: certain == "" && settled}}
	for _, to := range entered {
		found = append(found, place{dir: to, guess: !settled})
	}
	if certain == "" {
		found = append(found, place{dir: dir, guess: !settled || first == 1})
	}
	for i := len(found) - 1; i > 0; i-- {
		if slices.ContainsFunc(found[:i], func(p place) bool { return p.dir == found[i].dir && (!p.guess || found[i].guess) }) {
			found = slices.Delete(found, i, i+1)
		}
	}
	return found
}

// changesFolder says that a command may leave the shell in another folder.
func changesFolder(st step) bool {
	return runs(st, "cd", "chdir", "pushd", "popd") || runs(st, "eval") && strings.Contains(join(st.words), "cd")
}

// cdTarget is the path that a cd goes to; false when it can't be told.
func (c *checker) cdTarget(st step, dir string) (string, bool) {
	args := st.calls[0].args
	if len(args) > 1 || len(args) == 1 && !args[0].known() {
		return "", false
	}
	if len(args) == 0 {
		return c.home, true
	}
	if to := c.pathOf(args[0].text, dir); to != "" {
		return to, true
	}
	return dir + "/" + args[0].text, true
}

func runs(st step, names ...string) bool {
	return slices.ContainsFunc(st.calls, func(one call) bool { return slices.Contains(names, one.name) })
}

// checkTrains refuses a command that names something in the trains folder.
func (c *checker) checkTrains(s *script, low, dir string) string {
	for _, w := range s.words {
		if slices.ContainsFunc(c.pathsIn(w.text, dir), c.underTrains) {
			return sayTrains
		}
		if under, _ := c.globReach(w, dir); under {
			return sayTrains
		}
	}
	if dir != "" { // a file that isn't there yet, named without a /
		for _, cmd := range s.commands {
			if slices.ContainsFunc(cmd.writes, func(w redirect) bool { return !w.toFD && c.underTrains(c.target(w.target, dir)) }) {
				return sayTrains
			}
		}
	}
	if dir == "" {
		for _, name := range []string{"hopper/trains", ".local/state/hopper", "stop-all"} {
			if strings.Contains(low, name) {
				return sayTrains
			}
		}
	}
	return ""
}

var writers = []string{"tee", "mv", "cp", "rm", "ln", "touch", "chmod", "truncate", "dd", "install", "rsync",
	"python", "python3", "perl", "ruby", "node", "osascript", "bash", "sh", "zsh"}

// recordWriters change the files that they are given. Their names are also ordinary words, so only a
// program that runs counts, not any word.
var recordWriters = []string{"unlink", "rmdir", "trash", "shred", "chown", "patch", "sponge", "split", "csplit",
	"gzip", "gunzip", "ed", "ex", "vi", "vim", "curl", "wget"}

// target is the file that a redirection writes to, as an absolute path when the folder is known.
func (c *checker) target(w word, dir string) string {
	if name := c.pathOf(w.text, dir); name != "" {
		return name
	}
	return dir + "/" + w.text
}

// namesRecords says whether a command line names rex-pair's records, or a link to them.
func (c *checker) namesRecords(s *script, low, dir string) bool {
	return strings.Contains(low, "rex-pair-reviews") || dir != "" && underRecords(dir) ||
		slices.ContainsFunc(s.words, func(w word) bool { return slices.ContainsFunc(c.pathsIn(w.text, dir), underRecords) })
}

// writesRecords says whether a command writes something, in a command line that names rex-pair's
// records. rex-pair itself may, and text for another pane is checked on its own.
func (c *checker) writesRecords(st step, dir string) bool {
	exempt := slices.ContainsFunc(st.calls, func(one call) bool {
		return one.name == "rex-pair" || (one.name == "rex" || one.name == "tmux") && strings.HasPrefix(one.arg(0), "send")
	})
	for _, w := range st.writes {
		if w.toFD || w.target.known() && w.target.text == "/dev/null" {
			continue
		}
		if !exempt || !w.target.known() || underRecords(c.target(w.target, dir)) {
			return true
		}
	}
	if exempt {
		return false
	}
	if slices.ContainsFunc(st.calls, func(one call) bool { return one.name == "" || slices.Contains(recordWriters, one.name) }) {
		return true
	}
	sed := false
	for _, w := range st.words {
		name := w.text[strings.LastIndexByte(w.text, '/')+1:]
		switch {
		case slices.Contains(writers, name), name == "-delete":
			return true
		case name == "sed":
			sed = true
		case sed && (strings.HasPrefix(name, "-i") || strings.HasPrefix(name, "--in-place")):
			return true
		}
	}
	return false
}

// checkCall checks one program with its arguments.
func (c *checker) checkCall(one call, text string, sc scope) string {
	if one.moved {
		sc.dir = ""
	}
	if one.is(removers...) && c.removesTrains(one, sc.dir) {
		return sayTrains
	}
	if why := c.checkInner(one, sc); why != "" {
		return why
	}
	if c.any() && one.is("gh") {
		if why := c.checkGh(one, text, sc); why != "" {
			return why
		}
	}
	if c.any() && one.is("git") {
		if why := c.checkGit(one, sc); why != "" {
			return why
		}
	}
	return c.checkSends(one, sc)
}

// removesTrains says whether the call removes or moves a folder that holds the trains folder. For
// the programs that may as well only read it or write beside it, only in a suspect command.
func (c *checker) removesTrains(one call, dir string) bool {
	sure := slices.Contains([]string{"rm", "rmdir", "unlink", "trash", "mv"}, one.name)
	if !sure && !c.suspect {
		return false
	}
	args := one.args
	if one.name == "mv" && !c.suspect && len(args) > 0 {
		args = args[:len(args)-1] // moving something into it is fine
	}
	for _, w := range args {
		if w.isFlag() {
			continue
		}
		name := c.pathOf(w.text, dir)
		if name == "" && dir != "" {
			name = dir + "/" + w.text
		}
		if name != "" && (c.holdsTrains(name) || c.underTrains(name)) {
			return true
		}
		if _, holds := c.globReach(w, dir); holds {
			return true
		}
	}
	return false
}

// checkInner checks the command text that a shell or eval runs.
func (c *checker) checkInner(one call, sc scope) string {
	sc.followed = nil // another shell has only what is exported
	unsure := ""
	if c.suspect && !one.guess {
		unsure = sayText
	}
	text := func(w word, sc scope) string {
		if w.onlyUnknown() && unsure != "" {
			return unsure
		}
		return c.check(w.text, sc)
	}
	stdin := func() string {
		if sc.stdin != nil { // what it runs may still read the others
			others := sc
			others.texts = slices.DeleteFunc(slices.Clone(sc.texts), func(w word) bool { return w.text == sc.stdin.text })
			return text(*sc.stdin, others)
		}
		alone := sc // each text is checked here, so a shell in one needs no other
		alone.texts, alone.fed = nil, false
		for _, w := range sc.texts {
			if why := text(w, alone); why != "" {
				return why
			}
		}
		if sc.fed {
			return unsure
		}
		return ""
	}
	switch {
	case one.name == "eval":
		args := afterDashes(one.args)
		line := word{text: join(args)}
		for _, w := range args {
			line.pieces = append(line.pieces, w.pieces...)
		}
		return text(line, sc)
	case one.name == "trap":
		args := afterDashes(one.args)
		if len(args) == 0 || len(args) == len(one.args) && args[0].isFlag() || args[0].text == "-" {
			return ""
		}
		return text(args[0], sc)
	case one.name == "." || one.name == "source":
		args := one.args
		if len(args) > 1 && args[0].text == "-p" { // bash 5.3: where to look for the file
			args = args[2:]
		}
		args = afterDashes(args)
		switch {
		case len(args) == 0:
			return ""
		case args[0].output:
			return unsure
		case args[0].isInput():
			return stdin()
		}
		return ""
	case !one.is("su") && !slices.Contains(shells, one.name):
		return ""
	}
	run := readShell(one)
	for _, w := range run.texts {
		if why := text(w, sc); why != "" {
			return why
		}
	}
	for _, file := range run.starts {
		why := ""
		if file.output {
			why = unsure
		} else if file.isInput() {
			why = stdin()
		}
		if why != "" {
			return why
		}
	}
	if run.input {
		return stdin()
	}
	if len(run.script) == 0 {
		return ""
	}
	file := run.script[0]
	switch {
	case file.output:
		return unsure
	case file.isInput():
		return stdin()
	}
	// The file may be one of our programs.
	if name, _ := file.program(); !one.guess && slices.Contains([]string{"hopper", "git", "gh"}, name) {
		return c.checkWords(run.script, sc)
	}
	return ""
}

// afterDashes drops the -- that ends the options.
func afterDashes(args []word) []word {
	if len(args) > 0 && args[0].text == "--" {
		return args[1:]
	}
	return args
}

// isInput says that the file's name may stand for a descriptor, such as /dev/stdin or /proc/self/fd/0.
func (w word) isInput() bool {
	return strings.HasPrefix(w.text, "/dev/") || strings.HasPrefix(w.text, "/proc/")
}

// checkWords checks words that are a command by themselves.
func (c *checker) checkWords(words []word, sc scope) string {
	st := step{command: command{words: words}, calls: resolveCalls(words, nil)}
	if sc.depth++; sc.depth > 4 {
		return sayDeep
	}
	if why := c.checkProgram(st); why != "" {
		return why
	}
	for _, one := range st.calls {
		if why := c.checkCall(one, join(words), sc); why != "" {
			return why
		}
	}
	return ""
}

var (
	sendCommands = []string{"send", "send-key", "send-keys"}
	tmuxStarts   = []string{"new-window", "neww", "new-session", "new", "split-window", "splitw", "respawn-pane",
		"respawnp", "respawn-window", "respawnw", "run-shell", "run", "if-shell", "if", "pipe-pane", "pipep",
		"display-popup", "popup"}
	sendValues = []string{"-s", "-b", "-t", "-S", "-N", "--session", "--block", "--target", "--host", "-c"}
)

// checkSends checks text typed into another pane as if it were the command, in an unknown folder:
// each word, and all of them joined, because tmux types them one after another.
func (c *checker) checkSends(one call, sc scope) string {
	args := one.args
	if one.name == "tmux" {
		for len(args) > 0 && args[0].isFlag() {
			skip := 1
			if slices.Contains([]string{"-L", "-S", "-f", "-c", "-T"}, args[0].text) {
				skip = 2
			}
			args = args[min(skip, len(args)):]
		}
	}
	if len(args) == 0 || !one.is("rex", "tmux") {
		return ""
	}
	sent := slices.Contains(sendCommands, args[0].text)
	starts := one.name == "tmux" && slices.Contains(tmuxStarts, args[0].text)
	if !sent && !starts {
		return ""
	}
	var payload []word
	for i := 1; i < len(args); i++ {
		if slices.Contains(sendValues, args[i].text) {
			i++
		} else if !args[i].isFlag() {
			payload = append(payload, args[i])
		}
	}
	there := scope{sent: sent, depth: sc.depth, assigned: sc.assigned}
	for i, w := range payload {
		if why := c.check(w.text, there); why != "" {
			return why
		}
		if i == 0 || starts { // tmux new-window -n NAME git push ...
			if why := c.check(join(payload[i:]), there); why != "" {
				return why
			}
		}
	}
	return ""
}
