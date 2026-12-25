package train

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// A train's number: the first above every train of its day that this machine or GitHub knows. The records here, the
// release branches on origin, and the release PRs, whose branches may be gone: every one opened after since counts.
// A number has at most 6 digits; a longer one isn't a train's.

var trainNumber = regexp.MustCompile(`^[1-9][0-9]{0,5}$`)

// freeNumber returns the next free number of the train's day, or 0 when origin or GitHub doesn't answer. What git and
// gh say goes to stderr.
func (a *assembly) freeNumber(stderr io.Writer) (int, error) {
	refs, err := a.te.originAnswer(a.ctx, a.wt, stderr, "ls-remote", "origin", "refs/heads/release/"+a.day+"-*")
	if err != nil {
		return 0, a.stopped(nil)
	}
	used, err := a.client.ReleaseBranches(a.ctx, a.repo, a.since, stderr)
	if err != nil {
		return 0, a.stopped(nil)
	}
	names := append(trainstate.IDs(a.dir), strings.Split(refs, "\n")...)
	names = append(names, used...)
	day := strings.ReplaceAll(a.day, "-", "")
	highest := 0
	for _, name := range names {
		n := name[strings.LastIndex(name, "-")+1:]
		if !trainNumber.MatchString(n) {
			continue
		}
		ref := "refs/heads/release/" + a.day + "-" + n
		before, isRef := strings.CutSuffix(name, ref)
		isRef = isRef && before != "" && strings.ContainsRune(" \t\n\r\v\f", rune(before[len(before)-1]))
		if name != day+"-"+n && name != "release/"+a.day+"-"+n && !isRef {
			continue
		}
		if number, _ := strconv.Atoi(n); number > highest {
			highest = number
		}
	}
	if highest >= 999999 {
		return 0, a.fail(fmt.Sprintf("%s has no train numbers left for %s: the highest is 999999, and a train has it. Run hopper train assemble %s again tomorrow.",
			a.repo, a.day, a.repo))
	}
	return highest + 1, nil
}

// renumber gives the train the next free number, when another train took its own after it was built and tested.
// The branch is built again from the same commits, so that its merge messages name the right train; its files are
// the tested ones, so the tests needn't run again.
func (a *assembly) renumber() error {
	old, oldBranch, oldD := a.id, a.branch, a.d
	tested, ok, err := checkout.Ask(a.ctx, a.wt, "rev-parse", "HEAD^{tree}")
	if err != nil || !ok {
		return a.stopped(a.fail("couldn't read " + a.branch + " in " + a.wt + "."))
	}
	n, err := a.freeNumber(a.log)
	if err != nil {
		return err
	}
	if n == 0 {
		return a.fail("another train took the number " + old + ", and origin or GitHub didn't say which is free. Check your network and access, then run hopper train assemble " + a.repo + " again.")
	}
	a.number(n)
	if _, err := os.Lstat(a.d); err == nil || os.Rename(oldD, a.d) != nil {
		return a.fail("couldn't rename " + oldD + " to " + a.d + "; run hopper train assemble " + a.repo + " again.")
	}
	a.tell("hopper: another train took the number %s; this one is now %s.\n", old, a.id)
	a.say("train "+a.id+": assembling", nil)
	if a.te.gitIn(a.ctx, a.wt, a.log, "switch", "-q", "--discard-changes", "-C", a.branch, a.start) != nil {
		return a.stopped(a.fail(fmt.Sprintf("couldn't start %s from %s in %s; see %s.", a.branch, short(a.start), a.wt, a.logPath)))
	}
	for _, c := range a.merged {
		if !a.mergeCar(a.ctx, a.wt, text(c, "head"), a.message(c), a.rules).ok {
			return a.stopped(a.fail("couldn't merge " + text(c, "pr") + " again for train " + a.id + "; see " + a.logPath + "."))
		}
	}
	if a.caughtUp && !a.mergeCar(a.ctx, a.wt, a.base, a.catchUpMessage(), nil).ok {
		return a.stopped(a.fail(fmt.Sprintf("couldn't merge %s at %s again for train %s; see %s.", a.def, short(a.base), a.id, a.logPath)))
	}
	if now, _, _ := checkout.Ask(a.ctx, a.wt, "rev-parse", "HEAD^{tree}"); now != tested {
		return a.stopped(a.fail("train " + a.id + " came out different from the files that were tested as " + old + "; run hopper train assemble " + a.repo + " again."))
	}
	_ = a.te.gitIn(a.ctx, a.wt, a.log, "branch", "-q", "-D", oldBranch)
	head, _, err := checkout.Ask(a.ctx, a.wt, "rev-parse", "HEAD")
	if err != nil {
		return a.stopped(err)
	}
	a.rhead = head
	if a.was != "" {
		a.was += ", "
	}
	a.was += old
	return nil
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slugPart is slug_part: lower case, each run of other characters a -, none at either end.
func slugPart(text string) string {
	return strings.Trim(notSlug.ReplaceAllString(jsontext.Lower(text), "-"), "-")
}

// trainReviewID is the train's rex-pair review: train-<repo>-<id>, at most 64 characters.
func trainReviewID(repo, id string) string {
	owner, name, _ := strings.Cut(repo, "/")
	slug := slugPart(owner + "-" + name)
	slug = strings.TrimSuffix(slug[:max(0, min(len(slug), 64-7-len(id)))], "-")
	if slug == "" {
		slug = "repo"
	}
	return "train-" + slug + "-" + id
}
