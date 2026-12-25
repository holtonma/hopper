package train

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slots"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// The train's tests: the settings' tests, in the release folder with the cars merged. A test can fail because the
// machine is slow, so when a command fails and its runner listed at most retryMax failed tests in HOPPER_FAILED_TESTS,
// it runs once more with that list in HOPPER_RETRY_TESTS, to run only those. The whole command, because what comes
// after the tests in it hasn't run yet. What passes then is a flaky test, for the train's report.

const (
	retryMax  = 20
	testLimit = 24 * time.Hour // a command of the tests that runs longer is stopped
	keptLogs  = 30             // the logs of failed tests that are kept, the newest
	namesMax  = 30             // the failed tests that a bump names
)

// testResult is how a run of the tests went.
type testResult struct {
	ok     bool
	failed []string // the tests that the runner of the command that failed listed, cleaned
}

// runCommand runs one command of the settings in the release folder, all it prints to out. failed and retry are the
// lists of failed tests it gets, or "".
func (a *assembly) runCommand(out io.Writer, words []string, failed, retry string) error {
	expanded := make([]string, len(words))
	for i, w := range words {
		expanded[i] = expandTilde(a.env, strings.ReplaceAll(w, "{sha}", ""))
	}
	_, _ = fmt.Fprintf(out, "$ %s\n", strings.Join(words, " "))
	args := []string{"train-exec", a.lock.dir, strconv.Itoa(os.Getpid())}
	for _, folder := range a.te.path {
		args = append(args, "--path", folder)
	}
	vars := slices.DeleteFunc(a.te.vars(failed, retry), func(v string) bool { return strings.HasPrefix(v, "PATH=") })
	for _, v := range vars {
		args = append(args, "--set", v)
	}
	for _, name := range a.te.unset(failed, retry) {
		args = append(args, "--unset", name)
	}
	if a.buildSlot > 0 { // a hopper slot run in the tests runs in the train's slot
		args = append(args, "--set", slots.EnvName+"="+strconv.Itoa(a.buildSlot))
	}
	// This program starts each command (train-exec).
	_, err := proc.Run(a.ctx, proc.Cmd{
		Name: "hopper", Self: true, Args: append(append(args, "--"), expanded...), Dir: a.wt,
		Stdout: out, Stderr: out, Timeout: testLimit, Stop: 10 * time.Second,
	})
	// Its mark is a dead process's now.
	a.lock.clearDead()
	return err
}

// lines returns the lines of a file that aren't blank.
func listed(file string) ([]string, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, line := range strings.Split(string(text), "\n") {
		if strings.TrimSpace(line) != "" {
			found = append(found, line)
		}
	}
	return found, nil
}

var controlChars = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// localPath is a path of this machine in a test's name: absolute, or in the home folder, with at least two parts. It
// starts at the start, after a character that can't be part of a word or path, or after the // of file:///.
var localPath = regexp.MustCompile(`(^|[^\w.~/-]|//)((?:~|/[^\s/"'<>()\[\]{},;:]+)(?:/[^\s/"'<>()\[\]{},;:]+)+)`)

// cleanNames are the names of tests as a report has them: tabs as ": ", no control characters, no local paths, at
// most 300 characters each. The names are published (the bump's comment, the release PR), and a runner may name
// a test by its file's path on this machine.
func (a *assembly) cleanNames(names []string) []string {
	roots := []string{a.wt}
	if real, err := filepath.EvalSymlinks(a.wt); err == nil && real != a.wt {
		roots = append(roots, real)
	}
	clean := []string{}
	for _, name := range names {
		r := []rune(name)
		name = string(r[:min(1000, len(r))])
		name = controlChars.ReplaceAllString(strings.ReplaceAll(name, "\t", ": "), "")
		r = []rune(redactPaths(name, roots, a.env.Getenv("HOME")))
		clean = append(clean, string(r[:min(300, len(r))]))
	}
	return clean
}

// redactPaths takes the local paths out of text: a path in one of the release folders becomes relative to it, the
// home folder becomes ~, and every other local path keeps only its last part, as .../name. A folder counts only as a
// whole path or its start: /a/b is no part of /a/bc.
func redactPaths(text string, roots []string, home string) string {
	for _, root := range roots {
		if root = strings.TrimRight(root, "/"); root != "" {
			text = strings.ReplaceAll(text, root+"/", "")
			text = wholePath(root).ReplaceAllString(text, ".$1")
		}
	}
	if home = strings.TrimRight(home, "/"); home != "" {
		text = wholePath(home).ReplaceAllString(text, "~$1")
	}
	var b strings.Builder
	last := 0
	for _, m := range localPath.FindAllStringSubmatchIndex(text, -1) {
		path := text[m[4]:m[5]]
		b.WriteString(text[last:m[4]])
		b.WriteString(".../" + path[strings.LastIndex(path, "/")+1:])
		last = m[5]
	}
	b.WriteString(text[last:])
	return b.String()
}

// wholePath matches folder as a whole path, or as the start of one, followed by what comes after it.
func wholePath(folder string) *regexp.Regexp {
	return regexp.MustCompile(regexp.QuoteMeta(folder) + `($|[^\w.~-])`)
}

// runTests runs commands with the cars set, all they print to tlog. Only a file that can't be written is an error.
func (a *assembly) runTests(tlog string, commands []any, set string) (testResult, error) {
	if len(commands) > 0 {
		release, err := a.takeSlot()
		if err != nil {
			return testResult{}, err
		}
		defer release()
	}
	out, err := os.Create(tlog)
	if err != nil {
		return testResult{}, a.fail("can't write " + tlog + "; check the disk and its permissions, then run hopper train assemble again.")
	}
	defer out.Close()
	list := a.d + "/failed-tests"
	for _, command := range commands {
		var words []string
		for _, w := range asList(command) {
			words = append(words, jsontext.Text(w))
		}
		if os.WriteFile(list, nil, 0o666) != nil {
			return testResult{}, a.fail("can't write " + list + "; check the disk and its permissions, then run hopper train assemble again.")
		}
		if a.runCommand(out, words, list, "") == nil {
			continue
		}
		if err := a.stopped(nil); err != nil {
			return testResult{}, err
		}
		names, err := listed(list)
		if err != nil {
			return testResult{}, nil
		}
		failed := a.cleanNames(names)
		if len(names) < 1 || len(names) > retryMax {
			return testResult{failed: failed}, nil
		}
		_, _ = fmt.Fprintf(out, "--- %d failed test(s) once more\n", len(names))
		if a.runCommand(out, words, "", list) != nil {
			return testResult{failed: failed}, a.stopped(nil)
		}
		tests := []any{}
		for _, name := range failed {
			tests = append(tests, name)
		}
		var o jsontext.Object
		o.Set("command", strings.Join(words, " "))
		o.Set("with", set)
		o.Set("tests", tests)
		a.flaky = append(a.flaky, &o)
	}
	_ = os.Remove(list)
	return testResult{ok: true}, nil
}

// takeSlot waits for one of the machine's build slots, first in line, and returns what lets go of it. A slot that
// someone else holds is never taken from them.
func (a *assembly) takeSlot() (func(), error) {
	slot, err := slots.Take(a.ctx, a.env, slots.Request{Train: true, Who: "train " + a.repo + " " + a.id,
		Command: "the train's tests", Dir: a.wt}, func(s slots.Status, ahead int) {
		a.tell("hopper: waiting for a build slot: %d of %d in use; the train goes first (hopper slot status shows who).\n",
			s.InUse(), s.Limit)
	})
	if err != nil {
		if err := a.stopped(nil); err != nil {
			return nil, err
		}
		return nil, a.fail(err.Error() + "; then run hopper train assemble again.")
	}
	a.buildSlot = slot.N
	return func() {
		a.buildSlot = 0
		if err := slot.Release(); err != nil {
			a.env.Note(err.Error() + ".")
		}
	}, nil
}

// asList is a JSON list, or none.
func asList(v any) []any {
	list, _ := v.([]any)
	return list
}

// keepLog keeps the whole log of tests that failed in the repo's test-logs folder, which no train's end removes,
// and returns its name there. Only the newest are kept. A log it can't copy is an error, and tlog is then left
// as it is: the caller stops before anything removes it or runs the tests again into it.
func (a *assembly) keepLog(tlog string) (string, error) {
	folder := a.dir + "/test-logs"
	cant := a.fail("couldn't copy the tests' log " + tlog + " into " + folder + "; check the disk and its permissions, then run hopper train assemble again.")
	text, err := os.ReadFile(tlog)
	if err != nil || os.MkdirAll(folder, 0o777) != nil {
		return "", cant
	}
	for {
		a.failedRuns++
		name := fmt.Sprintf("%s-%s-%d.log", a.id, a.mark, a.failedRuns)
		f, err := os.OpenFile(folder+"/"+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", cant
		}
		_, err = f.Write(text)
		if closed := f.Close(); err != nil || closed != nil {
			_ = os.Remove(folder + "/" + name)
			return "", cant
		}
		pruneLogs(folder)
		a.env.Note("the whole log of the tests that failed is kept in " + folder + "/" + name + ".")
		return name, nil
	}
}

// pruneLogs keeps only the newest logs in folder.
func pruneLogs(folder string) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return
	}
	type kept struct {
		name string
		at   time.Time
	}
	var logs []kept
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() && strings.HasSuffix(entry.Name(), ".log") {
			logs = append(logs, kept{entry.Name(), info.ModTime()})
		}
	}
	slices.SortFunc(logs, func(x, y kept) int {
		if c := y.at.Compare(x.at); c != 0 {
			return c
		}
		return strings.Compare(y.name, x.name)
	})
	for _, old := range logs[min(keptLogs, len(logs)):] {
		_ = os.Remove(folder + "/" + old.name)
	}
}

// failedList is the part of a bump that names the tests that failed, up to the tests' last lines.
func failedList(names []string) string {
	if len(names) == 0 {
		return " "
	}
	text := "\nThe tests that failed:\n"
	for i, name := range names {
		if i == namesMax {
			text += fmt.Sprintf("- and %d more\n", len(names)-namesMax)
			break
		}
		text += "- " + name + "\n"
	}
	return text
}

// keptLine is the line of a bump that says where the whole log is: no path, since the comment is public.
func keptLine(name string) string {
	if name == "" {
		return ""
	}
	return "\nThe whole log is kept on the conductor's machine as test-logs/" + name + " in the repo's trains folder."
}

// tellFailed names on stderr the tests that failed.
func (a *assembly) tellFailed(names []string) {
	for i, name := range names {
		if i == namesMax {
			fmt.Fprintf(a.env.Stderr, "  and %d more\n", len(names)-namesMax)
			break
		}
		if i == 0 {
			fmt.Fprintln(a.env.Stderr, "hopper: the tests that failed:")
		}
		fmt.Fprintf(a.env.Stderr, "  %s\n", name)
	}
}

// RunTrainExec is train-exec LOCKDIR HOPPER-PID [--path DIR]... [--set NAME=VALUE]... [--unset NAME]... -- WORD...:
// the start of a command of the train's settings, which assemble runs in the release folder. It marks the train
// lock as held by this process, unless hopper has ended (another process may have the lock by now), and then becomes
// the command, so that the process with the mark is the command itself. It starts in hopper's own environment, so
// that its mark names it as hopper would see it, and gives the command the train's.
func RunTrainExec(ctx context.Context, args []string, env run.Env) int {
	if len(args) < 2 {
		return env.Fail(run.Usage, "train-exec takes the train lock's folder, hopper's pid and a command.")
	}
	dir, hopper, args := args[0], args[1], args[2:]
	var path, set, unset, words []string
	for len(args) > 0 {
		switch args[0] {
		case "--path", "--set", "--unset":
			if len(args) < 2 {
				return env.Fail(run.Usage, args[0]+" needs a value.")
			}
			switch args[0] {
			case "--path":
				path = append(path, args[1])
			case "--set":
				set = append(set, args[1])
			default:
				unset = append(unset, args[1])
			}
			args = args[2:]
		case "--":
			words, args = args[1:], nil
		default:
			return env.Fail(run.Usage, "unknown option for train-exec: "+args[0])
		}
	}
	if len(words) == 0 || !trainstate.WholePid.MatchString(hopper) {
		return env.Fail(run.Usage, "train-exec takes the train lock's folder, hopper's pid and a command.")
	}
	pid := os.Getpid()
	mark := dir + "/pid." + strconv.Itoa(pid)
	_ = os.WriteFile(mark, nil, 0o666) // a mark that can't be written fails no train
	held := dir + "/pid." + hopper
	if !lock.Alive(hopper) || !trainstate.IsFile(held) {
		_ = os.Remove(mark)
		_ = os.Remove(dir) // only when it is empty
		return run.Error
	}
	doing, train := "", ""
	if note := trainstate.ReadObject(held); note != nil {
		doing, train = text(note, "doing"), text(note, "train")
	}
	writeNote(ctx, dir, mark, doing, train, pid, true)
	// The train's environment: path_prepend before PATH, its settings, and the slot last.
	settings := proc.Without(os.Environ(), append(unset, proc.HopperOnly...)...) // also when started without --unset
	trainPath := env.Getenv("PATH")
	if len(path) > 0 {
		trainPath = strings.Join(path, ":") + ":" + trainPath
		settings = append(proc.Without(settings, "PATH"), "PATH="+trainPath)
	}
	for _, v := range set {
		name, _, _ := strings.Cut(v, "=")
		settings = append(proc.Without(settings, name), v)
	}
	settings = append(proc.Without(settings, "HOPPER_SLOT"), "HOPPER_SLOT=train")
	wd, err := os.Getwd()
	if err != nil {
		return env.Fail(run.Error, "can't tell which folder the command would run in; run hopper train assemble again.")
	}
	file := proc.LookIn(trainPath, wd, words[0])
	if file == "" {
		_, _ = fmt.Fprintf(env.Stderr, "hopper: %s: command not found\n", words[0])
		return 127
	}
	err = proc.Exec(file, words, settings)
	_, _ = fmt.Fprintf(env.Stderr, "hopper: %s: %v\n", words[0], err)
	if errors.Is(err, syscall.ENOENT) { // a path with a / that isn't there, as bash says
		return 127
	}
	return 126
}
