package worktree

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// grove is a place for hopper worktree prune: the clone git/app of o/app with the worktrees that the tests
// make. The gh on PATH answers about pull requests from the file prs, or prs-BRANCH when that is there, and
// about the board from the file board. It logs its calls, and so does git. lsof shows our own folder and those
// in the file cwds.
type grove struct {
	*place
	out strings.Builder
	now time.Time // what the clock says, or the real time
	// second makes the last look wait for the next second, as it really does. Without it, the marker is in the
	// far future, so that nothing counts as changed since.
	second bool
}

func newGrove(t *testing.T) *grove {
	t.Helper()
	p := &grove{place: newPlace(t)}
	t.Chdir(p.home)
	t.Setenv("HOME", p.home)
	p.git("config", "--global", "user.name", "t")
	p.git("config", "--global", "user.email", "t@example.com")
	p.write("ignore", ".env\ntmp/\nnode_modules/\n.venv/\n*.o\n")
	p.git("config", "--global", "core.excludesFile", p.home+"/ignore")
	p.git("-C", "origin", "config", "receive.denyCurrentBranch", "ignore")
	p.git("-C", "git/app", "remote", "set-url", "origin", "git@github.com:o/app.git")
	p.git("-C", "git/app", "config", "url."+p.home+"/origin.insteadOf", "git@github.com:o/app.git")
	p.program("gh", `cd '`+p.home+`' || exit 9
for a; do case "$a" in branch=*) branch="${a#branch=}" ;; esac; done
case "$*" in
  *HopperBranchPrs*) echo "pulls $branch" >>gh.log; cat "prs-$branch" 2>/dev/null || cat prs ;;
  *HopperProject*) echo board >>gh.log; cat board ;;
  *) exit 1 ;;
esac 2>/dev/null`)
	p.program("lsof", `printf 'p1\nfcwd\nn/proc/1/cwd (readlink: Permission denied)\nn%s\n' "$(pwd -P)"
[ ! -f '`+p.home+`/cwds' ] || sed 's/^/n/' '`+p.home+`/cwds'
exit 1`)
	p.lists("prs")
	p.write("board", boardWith(0, ""))
	p.breaks("", false, "")
	return p
}

// breaks makes git do something else (instead) when its arguments match a shell pattern: from the start, or
// only in the last look before a removal, which begins with the second list of the worktrees. The file hit
// says that it did. The script late, if there is one, runs once when the last look begins.
func (p *grove) breaks(pattern string, inLast bool, instead string) {
	p.t.Helper()
	for _, name := range []string{"bin/git", "listed", "last", "hit"} {
		p.remove(name)
	}
	if pattern == "" {
		pattern, instead = "-", ":"
	}
	when := "true"
	if inLast {
		when = "[ -e last ]"
	}
	p.gitThat(`was="$PWD"; cd '` + p.home + `'
echo "$* " >>git.log
case "$*" in *"worktree list --porcelain -z")
  if [ -e listed ] && [ ! -e last ]; then touch last; if [ -e late ]; then sh ./late; fi; fi
  touch listed ;;
esac
case "$*" in ` + pattern + `) if ` + when + `; then touch hit; ` + instead + `; fi ;; esac
cd "$was"`)
}

// wt makes the worktree git/app-NAME on a new branch from origin's main, which nobody touched for years.
func (p *grove) wt(name string) string {
	p.t.Helper()
	dir := p.home + "/git/app-" + name
	p.git("-C", "git/app", "worktree", "add", "-q", "--no-track", "-b", name, dir, "origin/main")
	p.old(dir)
	return dir
}

// old dates the files of a folder years back.
func (p *grove) old(dir string) {
	p.t.Helper()
	past := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	entries, err := os.ReadDir(dir)
	if err != nil {
		p.t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			if err := os.Chtimes(dir+"/"+entry.Name(), past, past); err != nil {
				p.t.Fatal(err)
			}
		}
	}
}

// more adds a commit to a worktree.
func (p *grove) more(dir, file string) {
	p.t.Helper()
	p.commit(strings.TrimPrefix(dir, p.home+"/"), file)
	p.old(dir)
}

// lists sets GitHub's pull requests.
func (p *grove) lists(file string, nodes ...string) { p.write(file, listOf(nodes...)) }

func listOf(nodes ...string) string {
	return fmt.Sprintf(`{"data":{"repository":{"pullRequests":{"totalCount":%d,"nodes":[%s]}}}}`, len(nodes), strings.Join(nodes, ","))
}

func pr(number int, state, head string) string {
	return fmt.Sprintf(`{"number":%d,"state":"%s","headRefOid":"%s","isCrossRepository":false}`, number, state, head)
}

// boardWith is a board with one issue of o/app, or an empty one for number 0.
func boardWith(number int, status string) string {
	issue := ""
	if number > 0 {
		issue = fmt.Sprintf(`{"id":"I","content":{"__typename":"Issue","id":"C","number":%d,"state":"OPEN","repository":{"nameWithOwner":"o/app"},`+
			`"labels":{"totalCount":0,"nodes":[]},"blockedBy":{"nodes":[]}},"status":{"name":"%s"}}`, number, status)
	}
	return `{"data":{"repositoryOwner":{"projectV2":{"id":"P","fields":{"nodes":[]},"items":{"pageInfo":{"hasNextPage":false},"nodes":[` +
		issue + `]}}}}}`
}

func (p *grove) run(args ...string) int {
	p.t.Helper()
	limits := pruneLimits
	if !p.second {
		next := int64(1) << 40
		limits.changed = func(info fs.FileInfo) (int64, uint64) {
			second, device := changed(info)
			if strings.HasPrefix(info.Name(), ".hopper-prune-") {
				next++
				second = next
			}
			return second, device
		}
	}
	return p.with(p.t.Context(), limits, args...)
}

func (p *grove) with(ctx context.Context, limits limits, args ...string) int {
	p.t.Helper()
	p.out.Reset()
	for _, name := range []string{"listed", "last", "git.log", "gh.log"} {
		p.remove(name)
	}
	env := p.env(&p.out)
	env.Clock = clock.Real()
	if !p.now.IsZero() {
		env.Clock.Now = func() time.Time { return p.now }
	}
	return prune(ctx, args, env, limits)
}

// ends runs hopper worktree prune, and checks its exit code and a part of what it says.
func (p *grove) ends(code int, want string, args ...string) {
	p.t.Helper()
	got := p.run(args...)
	if said := p.out.String() + p.stderr.String(); got != code || !strings.Contains(said, want) {
		p.t.Errorf("prune %q: exit %d, %q; want %d, %q", args, got, said, code, want)
	}
}

func (p *grove) has(name string) bool {
	_, err := os.Lstat(filepath.Join(p.home, name))
	return err == nil
}

func (p *grove) read(name string) string {
	p.t.Helper()
	text, err := os.ReadFile(filepath.Join(p.home, name))
	if err != nil {
		p.t.Fatal(err)
	}
	return string(text)
}

// asked is what git ran since the last start, or "".
func (p *grove) asked() string {
	p.t.Helper()
	if !p.has("git.log") {
		return ""
	}
	return p.read("git.log")
}

func (p *grove) mode(dir string, mode os.FileMode) {
	p.t.Helper()
	if err := os.Chmod(dir, mode); err != nil {
		p.t.Fatal(err)
	}
}

// answer is a worktree in --json.
type answer struct {
	Path, Repo, Why, Note    string
	Issue, Error             *string
	Removable, Main, Missing bool
	Removed                  bool
	BranchDeleted            bool `json:"branch_deleted"`
	Reasons                  []string
	Size                     *int64
}

func (p *grove) answers() []answer {
	p.t.Helper()
	var all []answer
	if err := json.Unmarshal([]byte(p.out.String()), &all); err != nil {
		p.t.Fatalf("%v in %q; stderr %q", err, &p.out, &p.stderr)
	}
	return all
}

// about is what a new list says about dir.
func (p *grove) about(dir string) answer {
	p.t.Helper()
	p.run("o/app", "--json")
	for _, a := range p.answers() {
		if a.Path == dir {
			return a
		}
	}
	p.t.Fatalf("%s isn't listed: %s", dir, &p.out)
	return answer{}
}

// unforced checks that git was never told to remove more than it would by itself.
func (p *grove) unforced() {
	p.t.Helper()
	for line := range strings.Lines(p.asked()) {
		for _, word := range []string{" --force ", " -f ", " -D ", " worktree prune "} {
			if strings.Contains(line, word) {
				p.t.Errorf("it ran git %s", line)
			}
		}
	}
}

// stays checks that --remove leaves dir alone, with want in what it says.
func (p *grove) stays(dir, want string) {
	p.t.Helper()
	code := p.run("--remove", dir)
	if said := p.out.String() + p.stderr.String(); code == run.OK || !strings.Contains(said, want) {
		p.t.Errorf("--remove %s: exit %d, %s; want %q", dir, code, said, want)
	}
	if _, err := os.Stat(dir); err != nil || strings.Contains(p.asked(), "worktree remove") {
		p.t.Errorf("--remove %s touched it: %v", dir, err)
	}
	p.unforced()
}

// Every reason to keep a worktree, in the list and with --remove.
func TestKept(t *testing.T) {
	const pane = ".local/state/hopper/wake/b.json"
	issue := func(p *grove, text string) { p.git("-C", "git/app", "config", "branch.x.hopperIssue", text) }
	upstream := func(p *grove) {
		p.git("-C", "git/app", "config", "branch.x.remote", "origin")
		p.git("-C", "git/app", "config", "branch.x.merge", "refs/heads/up")
	}
	tests := []struct {
		name, want string
		make       func(p *grove, dir string)
	}{
		{"locked", "locked (git worktree lock)", func(p *grove, dir string) { p.git("-C", "git/app", "worktree", "lock", dir) }},
		{"in progress", "o/app#1 is in progress", func(p *grove, _ string) {
			issue(p, "o/app#1")
			p.write("board", boardWith(1, "In progress"))
		}},
		{"in review", "o/app#1 is in review", func(p *grove, _ string) {
			issue(p, "o/app#1")
			p.write("board", boardWith(1, "In Review"))
		}},
		{"no board", "can't read the board to see whether o/app#1 is being worked on", func(p *grove, _ string) {
			issue(p, "o/app#1")
			p.remove("board")
		}},
		{"no project", "can't read the board to see whether o/app#1 is being worked on", func(p *grove, _ string) {
			issue(p, "o/app#1")
			p.write(".config/hopper/config", "checkout.o/app="+p.home+"/git/app\n")
		}},
		{"an odd issue", "can't tell whether its issue is being worked on", func(p *grove, _ string) { issue(p, "garden") }},
		{"another branch", "its branch or commit just changed", func(p *grove, _ string) {
			p.breaks(`*symbolic-ref\ -q\ HEAD`, false, "echo refs/heads/other; exit 0")
		}},
		{"changed", "uncommitted changes or untracked files", func(p *grove, _ string) { p.write("git/app-x/a", "other") }},
		{"untracked", "uncommitted changes or untracked files", func(p *grove, dir string) {
			p.git("-C", dir, "config", "status.showUntrackedFiles", "no")
			p.write("git/app-x/new", "x")
		}},
		{"a merge", "a rebase, merge or bisect is in progress", func(p *grove, _ string) { p.write("git/app/.git/worktrees/app-x/MERGE_HEAD", "x") }},
		{"a rebase", "a rebase, merge or bisect is in progress", func(p *grove, _ string) { p.write("git/app/.git/worktrees/app-x/rebase-merge/x", "x") }},
		{"a bisect", "a rebase, merge or bisect is in progress", func(p *grove, _ string) { p.write("git/app/.git/worktrees/app-x/BISECT_LOG", "x") }},
		{"assume unchanged", "assume-unchanged or skip-worktree", func(p *grove, dir string) {
			p.git("-C", dir, "update-index", "--assume-unchanged", "a")
			p.write("git/app-x/a", "other")
		}},
		{"skip worktree", "assume-unchanged or skip-worktree", func(p *grove, dir string) { p.git("-C", dir, "update-index", "--skip-worktree", "a") }},
		{"recent", "changed within --older-than", func(p *grove, dir string) {
			now := time.Now()
			if err := os.Chtimes(dir+"/a", now, now); err != nil {
				p.t.Fatal(err)
			}
		}},
		{"ignored", "ignored files that can't be rebuilt: .env, tmp/", func(p *grove, _ string) {
			p.write("git/app-x/.env", "k")
			p.write("git/app-x/tmp/notes", "k")
		}},
		{"many ignored", "can't be rebuilt: 1.o, 2.o, 3.o and 2 more", func(p *grove, _ string) {
			for n := range 5 {
				p.write(fmt.Sprintf("git/app-x/%d.o", n+1), "k")
			}
		}},
		{"an odd name", "can't be rebuilt: a?b.o", func(p *grove, _ string) { p.write("git/app-x/a\nb.o", "k") }},
		{"modules", "it has submodules", func(p *grove, _ string) { p.write("git/app/.git/worktrees/app-x/modules/x", "k") }},
		{"a submodule", "it has submodules", func(p *grove, dir string) {
			p.git("-C", dir, "update-index", "--add", "--cacheinfo", "160000,"+p.git("-C", dir, "rev-parse", "HEAD")+",dep")
			p.git("-C", dir, "commit", "-q", "-m", "dep")
		}},
		{"a worktree inside", "another worktree is inside it: HOME/git/app-x/tmp/in", func(p *grove, dir string) {
			p.git("-C", "git/app", "worktree", "add", "-q", "--detach", dir+"/tmp/in", "origin/main")
		}},
		{"a checkout inside", "another git checkout is inside it: node_modules/dep/.git", func(p *grove, dir string) {
			p.git("init", "-q", dir+"/node_modules/dep")
		}},
		{"a bare one inside", "another git checkout is inside it: node_modules/dep.git/HEAD", func(p *grove, dir string) {
			p.git("init", "-q", "--bare", dir+"/node_modules/dep.git")
		}},
		{"a process", "in use: a process or a registered pane is in it", func(p *grove, dir string) { p.write("cwds", dir+"/node_modules\n") }},
		{"a pane", "in use: a process or a registered pane is in it", func(p *grove, dir string) { p.write(pane, `{"dir":"`+dir+`"}`) }},
		{"a pane without a folder", "wake/b.json is unreadable", func(p *grove, _ string) { p.write(pane, `{"dir":3}`) }},
		{"a pane that is a list", "wake/b.json is unreadable", func(p *grove, _ string) { p.write(pane, `[]`) }},
		{"a broken pane", "wake/b.json is unreadable", func(p *grove, _ string) { p.write(pane, `x`) }},
		{"two panes in a file", "wake/b.json is unreadable", func(p *grove, dir string) { p.write(pane, `{"dir":"/a"} {"dir":"`+dir+`"}`) }},
		{"a pane and broken text", "wake/b.json is unreadable", func(p *grove, _ string) { p.write(pane, `{"dir":"/a"} x`) }},
		{"a pane and half another", "wake/b.json is unreadable", func(p *grove, dir string) { p.write(pane, `{"dir":"/a"} {"dir":"`+dir+`"`) }},
		{"no panes folder", "hopper/wake is unreadable", func(p *grove, _ string) { p.write(filepath.Dir(pane), "a file") }},
		{"a blind lsof", "lsof doesn't show this process's own folder", func(p *grove, _ string) { p.program("lsof", "echo n/elsewhere") }},
		{"a killed lsof", "lsof didn't finish", func(p *grove, _ string) { p.program("lsof", "pwd -P | sed s/^/n/; kill -9 $$") }},
		{"no lsof", "lsof isn't on PATH", func(p *grove, _ string) {
			p.remove("bin/lsof")
			p.tools("sh", "cat", "du", "touch", "git")
		}},
		{"no default branch", "can't tell the default branch; run git remote set-head", func(p *grove, _ string) {
			p.remove("git/app/.git/refs/remotes/origin")
			p.remove("git/app/.git/packed-refs")
		}},
		{"no answer", "GitHub can't say whether x has an open or a merged PR", func(p *grove, _ string) { p.remove("prs") }},
		{"no answer about the upstream", "GitHub can't say whether up has an open or a merged PR", func(p *grove, _ string) {
			upstream(p)
			p.write("prs-up", "nope")
		}},
		{"open", "PR #7 is open", func(p *grove, _ string) { p.lists("prs-x", pr(6, "MERGED", "y"), pr(7, "OPEN", "x")) }},
		{"the upstream's is open", "PR #7 is open", func(p *grove, _ string) {
			upstream(p)
			p.lists("prs-up", pr(7, "OPEN", "x"))
		}},
		{"no fetch", "not merged: couldn't fetch origin/main, and x has no PR", func(p *grove, _ string) { p.remove("origin") }},
		{"not merged", "not merged: not in origin/main, and x has no PR", func(p *grove, dir string) { p.more(dir, "b") }},
		{"more commits", "it has commits that are in no merged or closed PR", func(p *grove, dir string) {
			p.more(dir, "b")
			p.lists("prs", pr(7, "MERGED", p.git("-C", "origin", "rev-parse", "HEAD")), pr(6, "CLOSED", strings.Repeat("1", 40)))
		}},
		{"detached", "detached at a commit that isn't in origin/main", func(p *grove, dir string) {
			p.git("-C", dir, "switch", "-q", "--detach")
			p.more(dir, "b")
		}},
		{"detached, no fetch", "detached, and couldn't fetch origin/main", func(p *grove, dir string) {
			p.git("-C", dir, "switch", "-q", "--detach")
			p.remove("origin")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newGrove(t)
			dir := p.wt("x")
			tt.make(p, dir)
			want := strings.ReplaceAll(tt.want, "HOME", p.home)
			if a := p.about(dir); a.Removable || !strings.Contains(strings.Join(a.Reasons, "; "), want) || a.Size != nil {
				t.Errorf("listed as %+v, want %q; stderr %q", a, want, &p.stderr)
			}
			p.stays(dir, want)
		})
	}
}

// tools makes a PATH with only these programs, besides those in bin.
func (p *grove) tools(names ...string) {
	p.t.Helper()
	p.write("tools/readme", "")
	for _, name := range names {
		for _, dir := range filepath.SplitList(os.Getenv("PATH"))[1:] {
			if _, err := os.Stat(dir + "/" + name); err == nil {
				if err := os.Symlink(dir+"/"+name, p.home+"/tools/"+name); err != nil {
					p.t.Fatal(err)
				}
				break
			}
		}
	}
	p.t.Setenv("PATH", p.home+"/bin:"+p.home+"/tools")
}

// Folders that stay by their names, and paths that nobody can be sure about.
func TestKeptFolders(t *testing.T) {
	p := newGrove(t)
	const unplain = "lsof can't show its path plainly"
	for name, want := range map[string]string{
		"train": "the release folder of " + p.home + "/git/app", "lane2": "a lane's folder", "ü": unplain, `a\b`: unplain, "a\nb": unplain,
	} {
		dir := p.home + "/git/app-" + name
		p.git("-C", "git/app", "worktree", "add", "-q", "--detach", dir, "origin/main")
		p.old(dir)
		if a := p.about(dir); a.Removable || !strings.Contains(strings.Join(a.Reasons, "; "), want) {
			t.Errorf("%q is %+v, want %s", name, a, want)
		}
		p.stays(dir, want)
	}
	if a := p.about(p.wt("lanes")); !a.Removable {
		t.Errorf("it only looks like a lane: %+v", a)
	}
	if os.Geteuid() != 0 { // root reads everything
		dir := p.wt("shut")
		p.write("git/app-shut/node_modules/a/x", "")
		p.mode(dir+"/node_modules/a", 0)
		a := p.about(dir)
		p.stays(dir, "can't look into all its folders")
		p.mode(dir+"/node_modules/a", 0o777)
		if a.Removable {
			t.Errorf("nobody can look into it: %+v", a)
		}
	}
	// Without its .git file, git answers for the checkout around the folder.
	lost, in := p.wt("lost"), p.home+"/git/app/tmp/in"
	p.git("-C", "git/app", "worktree", "add", "-q", "--detach", in, "origin/main")
	for _, dir := range []string{lost, in} {
		if err := os.Remove(dir + "/.git"); err != nil {
			t.Fatal(err)
		}
		if a := p.about(dir); a.Removable || a.Reasons[0] != "git can't read it as a worktree of "+p.home+"/git/app" {
			t.Errorf("%s is %+v", dir, a)
		}
		p.stays(dir, "isn't the folder of a worktree")
	}
}

func TestRebuilt(t *testing.T) {
	for path, want := range map[string]bool{
		"node_modules/": true, "web/node_modules/": true, ".venv/": true, ".venv/lib/x": true, "vendor/bundle/": true,
		"a/__pycache__/": true, "a/__pycache__/x.pyc": true, ".DS_Store": true, "web/.DS_Store": true,
		"node_modules": false, ".venv": false, "vendor/bundle": false, "node_modules/.env": false, "x.pyc": false,
		"my.DS_Store": false, "__pycache__/x": false, "tmp/": false,
	} {
		if got := rebuilt(path); got != want {
			t.Errorf("%s: got %v", path, got)
		}
	}
}

// Each question to git whose answer decides whether a worktree stays, when git fails or is killed: in the
// list, in the first look and in the last one. The exceptions are in TestGitWithAnotherWay.
func TestPruneGitThatFails(t *testing.T) {
	p := newGrove(t)
	dir := p.wt("x")
	p.git("-C", dir, "config", "branch.x.remote", "origin")
	p.git("-C", dir, "config", "branch.x.merge", "refs/heads/up")
	if a := p.about(dir); !a.Removable {
		t.Fatalf("it must be one that can go: %+v", a)
	}
	const release = `*app-x\ config*releaseFolder*`
	for _, question := range []string{
		release, `*config*.hopperIssue`, `*config*branch.x.remote`, `*config*branch.x.merge`, `*worktree\ list*`,
		`*app-x\ *--git-common-dir`, `*--show-toplevel`, `*--absolute-git-dir`, `*--verify\ HEAD`, `*symbolic-ref\ -q\ HEAD`,
		`*status*--ignore-submodules=none`, `*ls-files\ -v*`, `*ls-files\ -s*`, `*--ignored=matching`,
		`*symbolic-ref*origin/HEAD`, `*fetch*`, `*merge-base*`,
	} {
		for _, instead := range []string{"exit 128", "kill -9 $$"} {
			p.breaks(question, false, instead)
			p.stays(dir, "")
			if !p.has("hit") {
				t.Errorf("%s wasn't asked", question)
			}
			if question != release { // the list asks that about a clone's main folder, or leaves the clone out
				p.breaks(question, false, instead)
				p.run("o/app", "--json")
				if strings.Contains(p.out.String(), `"removable": true`) || !p.has("hit") {
					t.Errorf("%s, %s: listed as %s (asked: %v)", question, instead, &p.out, p.has("hit"))
				}
			}
			p.breaks(question, true, instead)
			p.stays(dir, "")
			if !p.has("hit") {
				t.Errorf("the last look didn't ask %s", question)
			}
		}
	}
}

// Questions that have another way to the answer.
func TestGitWithAnotherWay(t *testing.T) {
	p := newGrove(t)
	dir := p.wt("x")
	p.breaks("*get-url*", false, "exit 128")
	if a := p.about(dir); !a.Removable || a.Repo != "o/app" || !p.has("hit") {
		t.Errorf("the config has the URL too: %+v", a)
	}
	p.breaks(`*--porcelain\ -z`, false, "exit 129")
	if a := p.about(dir); !a.Removable || !p.has("hit") {
		t.Errorf("an old git has no -z: %+v", a)
	}
	// A pull request whose commit isn't here proves nothing; the next one can. A merged one comes first.
	p.breaks("", false, "")
	p.more(dir, "b")
	head := p.git("-C", dir, "rev-parse", "HEAD")
	p.lists("prs", pr(8, "MERGED", strings.Repeat("1", 40)), pr(7, "CLOSED", head))
	if a := p.about(dir); a.Why != "PR #7 closed, not merged" {
		t.Errorf("got %+v", a)
	}
	p.lists("prs", pr(7, "CLOSED", head), pr(6, "MERGED", head))
	if a := p.about(dir); a.Why != "PR #6 merged" {
		t.Errorf("got %+v", a)
	}
}

// What changes between the first and the last look keeps the worktree.
func TestLastLook(t *testing.T) {
	tests := []struct{ name, want, script string }{
		{"a file", "uncommitted changes", `echo x >git/app-x/new`},
		{"a release folder", "it is a release folder", `git -C git/app config hopper.releaseFolder true`},
		{"a commit", "its branch or commit just changed", `git -C git/app-x commit -q --allow-empty -m new`},
		{"a lock", "locked (git worktree lock)", `git -C git/app worktree lock "$PWD/git/app-x"`},
		{"its issue", "o/app#1 is in progress", `echo '` + boardWith(1, "In progress") + `' >board`},
		{"the board", "can't read the board to see whether o/app#1", `rm board`},
		{"a pull request", "PR #7 is open", `echo '` + listOf(pr(7, "OPEN", "x")) + `' >prs`},
		{"a process", "in use: a process or a registered pane is in it", `echo "$PWD/git/app-x" >cwds`},
		{"a pane", "in use: a process or a registered pane is in it",
			`mkdir -p .local/state/hopper/wake; echo "{\"dir\":\"$PWD/git/app-x\"}" >.local/state/hopper/wake/b.json`},
		{"lsof", "can't tell whether it is in use", `echo 'echo n/elsewhere' >bin/lsof`},
		{"an old ignored file", "can't be rebuilt: .env", `mv old.env git/app-x/.env`},
		{"the default branch", "not merged: not in origin/main", `git -C origin reset -q --hard elsewhere`},
		{"the network", "not merged: couldn't fetch origin/main", `mv origin away`},
		{"its entry", "git doesn't list it as a worktree any more", `mv git/app/.git/worktrees/app-x away`},
		{"a checkout inside", "another git checkout is inside it", `git init -q git/app-x/node_modules/dep`},
		{"a time", "it changed during the last look at it", `touch -t 202001010000 git/app-x/a`},
		{"a folder", "it changed during the last look at it", `mkdir git/app-x/empty`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newGrove(t)
			p.second = strings.HasPrefix(tt.want, "it changed during")
			p.git("-C", "origin", "switch", "-q", "--orphan", "elsewhere")
			p.git("-C", "origin", "commit", "-q", "--allow-empty", "-m", "other")
			p.git("-C", "origin", "switch", "-q", "main")
			dir := p.wt("x")
			p.git("-C", dir, "config", "branch.x.hopperIssue", "o/app#1")
			p.write("old.env", "k")
			p.write("late", "PATH=\"${PATH#*:}\"\n"+tt.script+"\n") // with the real git
			if a := p.about(dir); !a.Removable {
				t.Fatalf("it must be one that can go: %+v", a)
			}
			p.stays(dir, tt.want)
			if !p.has("last") {
				t.Error("there was no last look")
			}
		})
	}
}

// The change time tells, not the modification time, which can be set back.
func TestStill(t *testing.T) {
	p := newGrove(t)
	dir := p.wt("x")
	p.write("git/app-x/web/node_modules/x", "k")
	p.write("git/app-x/vendor/bundle/x", "k")
	env := p.env(&p.out)
	env.Clock = clock.Real()
	real := &pruner{env: env, limits: pruneLimits}
	mark, err := real.marker(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	says := func(what, want string) {
		t.Helper()
		l := &look{p: real, t: tree{path: dir}}
		if l.still(mark); strings.Join(l.reasons, "; ") != want {
			t.Errorf("%s: %q, want %q", what, l.reasons, want)
		}
	}
	says("what changed before", "")
	p.write("git/app-x/web/node_modules/y", "k")
	p.write("git/app-x/vendor/bundle/y", "k")
	says("what can be put back", "")
	p.old(dir)
	says("a time that was set back", "it changed during the last look at it")
	if entries, err := os.ReadDir(p.home + "/git"); err != nil || len(entries) != 2 {
		t.Errorf("the marker is left: %v, %v", entries, err)
	}
	p.remove("git/app-x")
	says("gone", "can't look into all its folders")
}

func TestMarkerFails(t *testing.T) {
	p := newGrove(t)
	dir := p.wt("x")
	env := p.env(&p.out)
	env.Clock = clock.Clock{Sleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() }}
	m := &pruner{env: env, limits: pruneLimits}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.marker(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
	if _, err := m.marker(t.Context(), dir+"/none"); err == nil {
		t.Error("there is no such folder")
	}
	m.limits.changed = func(fs.FileInfo) (int64, uint64) { return 5, 1 }
	if _, err := m.marker(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "stands still") {
		t.Errorf("a clock that stands still: %v", err)
	}
	device := uint64(0)
	m.limits.changed = func(fs.FileInfo) (int64, uint64) { device++; return 5, device }
	if _, err := m.marker(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "it isn't on the file system of") {
		t.Errorf("another file system: %v", err)
	}
	if os.Geteuid() != 0 {
		p.mode(p.home+"/git", 0o555)
		p.stays(dir, "can't write in "+p.home+"/git")
		p.mode(p.home+"/git", 0o777)
	}
}

func TestPruneRemove(t *testing.T) {
	p := newGrove(t)
	p.second = true
	removes := func(name, note string, deleted bool) {
		t.Helper()
		code := p.run("--remove", "git/app-"+name, "--json")
		all := p.answers()
		if len(all) != 1 || code != run.OK || !all[0].Removed || all[0].BranchDeleted != deleted || all[0].Note != note || p.has("git/app-"+name) {
			t.Errorf("--remove %s: exit %d, %+v, %q", name, code, all, &p.stderr)
		}
		p.unforced()
		p.breaks("", false, "")
		if left := p.git("-C", "git/app", "for-each-ref", "refs/heads/"+name) != ""; left == deleted {
			t.Errorf("the branch %s is there: %v", name, left)
		}
	}
	unmerged := func(name string) string {
		return "the branch " + name + " stays: git branch -d can't see that it is merged"
	}
	tracks := func(name, branch string) {
		p.git("-C", "git/app", "config", "branch."+name+".remote", "origin")
		p.git("-C", "git/app", "config", "branch."+name+".merge", "refs/heads/"+branch)
	}

	p.wt("none")
	p.git("-C", "git/app", "config", "branch.none.hopperIssue", "o/app#3")
	removes("none", "", true)
	if a := p.answers()[0]; a.Issue == nil || *a.Issue != "o/app#3" || a.Why != "merged into main" || a.Size == nil || *a.Size <= 0 {
		t.Errorf("got %+v", a)
	}
	// GitHub, the board and origin are asked again right before it.
	if got := p.read("gh.log"); got != "board\npulls none\nboard\npulls none\n" {
		t.Errorf("gh was asked %q", got)
	}
	if log := p.read("git.log"); strings.Count(log, "-c maintenance.auto=false -c gc.auto=0 fetch -q origin main ") != 2 {
		t.Errorf("git ran %s", log)
	}

	// Merged on origin only: the clone's own main stays behind, so git must be told.
	dir := p.wt("gone")
	p.more(dir, "b")
	p.git("-C", dir, "push", "-q", p.home+"/origin", "gone:main")
	tracks("gone", "gone")
	removes("gone", "", true)
	p.wt("there")
	tracks("there", "main")
	removes("there", "", true)
	p.wt("a=b") // -c can't name it
	removes("a=b", unmerged("a=b"), false)

	// Without an answer about the upstream, the branch and its settings are left alone.
	p.wt("unsure")
	tracks("unsure", "unsure")
	p.breaks("*for-each-ref*", false, "exit 128")
	removes("unsure", "the branch unsure stays: git can't tell its upstream", false)
	p.wt("unsure2")
	tracks("unsure2", "main")
	p.breaks(`*--verify\ refs/remotes/origin/main`, false, "exit 128")
	removes("unsure2", "the branch unsure2 stays: git rev-parse failed in "+p.home+"/git/app; check that folder and try again", false)
	p.breaks("", false, "")
	if got := p.git("-C", "git/app", "config", "branch.unsure.merge"); got != "refs/heads/unsure" {
		t.Errorf("its upstream is now %q", got)
	}

	dir = p.wt("squash")
	p.more(dir, "c")
	p.lists("prs", pr(9, "MERGED", p.git("-C", dir, "rev-parse", "HEAD")))
	removes("squash", unmerged("squash"), false)
	p.lists("prs")

	p.git("-C", "git/app", "switch", "-q", "-c", "side")
	main, detached := p.home+"/git/app-main", p.home+"/git/app-det"
	p.git("-C", "git/app", "worktree", "add", "-q", main, "main")
	p.old(main)
	removes("main", "the branch main stays: it is the default branch", false)
	p.git("-C", "git/app", "worktree", "add", "-q", "--detach", detached, "origin/main")
	p.old(detached)
	p.ends(run.OK, "  removed    "+detached+"  (detached)  merged into main, ", "--remove", detached)
	p.stays(p.home+"/git/app", "the main checkout")
}

func TestRemovalThatFails(t *testing.T) {
	p := newGrove(t)
	dir := p.wt("x")
	p.breaks(`*worktree\ remove*`, false, "echo 'fatal: no way' >&2; echo more >&2; exit 128")
	p.ends(run.Error, "  failed     "+dir+"  (x)  git couldn't remove it: fatal: no way\n", "--remove", dir)
	p.breaks(`*worktree\ remove*`, false, "exec sleep 60")
	short := pruneLimits
	short.remove = 100 * time.Millisecond
	if code := p.with(t.Context(), short, "--remove", dir); code != run.Error || !strings.Contains(p.out.String(), "git took more than 100ms to remove it") {
		t.Errorf("exit %d, %q", code, &p.out)
	}
	p.breaks("", false, "")
	for _, script := range []string{"exit 1", "echo much", ":"} {
		p.program("du", script)
		if a := p.about(dir); !a.Removable || a.Size != nil {
			t.Errorf("du says nothing: %+v", a)
		}
	}
	p.ends(run.OK, "merged into main, size unknown\n", "o/app")
	p.program("du", "echo 3145728") // in KB: more bytes than a 32-bit int holds
	if a := p.about(dir); a.Size == nil || *a.Size != 3<<30 {
		t.Errorf("3 GB: %+v", a)
	}
	p.ends(run.OK, "Can be removed: 1 worktree, 3 GB.", "o/app")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := p.with(ctx, pruneLimits, "--remove", dir); code != run.Error || !p.has("git/app-x") {
		t.Errorf("stopped: exit %d", code)
	}
}

func TestMissing(t *testing.T) {
	p := newGrove(t)
	gone, lock, only, kept := p.wt("gone"), p.wt("lock"), p.wt("only"), p.wt("kept")
	p.git("-C", "git/app", "worktree", "lock", lock)
	p.git("-C", only, "switch", "-q", "--detach")
	p.git("-C", kept, "switch", "-q", "--detach")
	p.more(only, "b")
	head := p.git("-C", only, "rev-parse", "HEAD")[:12]
	for _, dir := range []string{gone, lock, only, kept} {
		p.remove(strings.TrimPrefix(dir, p.home+"/"))
	}
	for dir, want := range map[string]string{
		gone: "its folder is gone; if it was moved, run git worktree repair in it.", kept: "its folder is gone; if it was moved",
		lock: "its folder is gone, but it is locked",
		only: "its folder is gone, and no branch has its commit " + head + "; to keep that, run git branch NAME " + head + " in ",
	} {
		if a := p.about(dir); !a.Missing || a.Removable || !strings.HasPrefix(a.Reasons[0], want) {
			t.Errorf("%+v, want %s", a, want)
		}
	}
	p.ends(run.Error, "isn't the folder of a worktree", "--remove", gone)
	if !p.has("git/app/.git/worktrees/app-gone") {
		t.Error("its entry was cleared")
	}
}

func TestScope(t *testing.T) {
	p := newGrove(t)
	p.ends(run.Nothing, "hopper: no worktrees besides the main checkout.\n", "--all")
	dir, busy := p.wt("x"), p.wt("busy")
	p.write("cwds", busy+"\n")
	p.ends(run.Usage, "not in a GitHub checkout")
	p.ends(run.Nothing, "hopper: no local checkout of o/none found under: "+p.home+"/git.\n", "o/none")
	t.Setenv("GIT_DIR", "/nowhere") // as a hook would
	p.ends(run.OK, "o/app  "+p.home+"/git/app\n  removable  "+dir+"  (x)  merged into main, ", "O/App")
	for _, part := range []string{"  kept       " + busy + "  (busy)  in use", "Can be removed: 1 worktree, "} {
		if !strings.Contains(p.out.String(), part) {
			t.Errorf("no %q in %s", part, &p.out)
		}
	}
	t.Chdir(dir) // and so this one is in use
	p.ends(run.OK, dir+"  (x)  in use")
	t.Chdir(p.home)

	copied := p.home + "/git/copy"
	if err := os.CopyFS(copied, os.DirFS(dir)); err != nil {
		t.Fatal(err)
	}
	p.ends(run.Error, "git doesn't list "+copied+" as a worktree", "--remove", copied)
	p.remove("git/copy")
	p.git("-C", "git/app", "config", "hopper.releaseFolder", "true")
	p.ends(run.Error, "is a release folder, which prune never removes", "--remove", dir)
	p.git("init", "-q", "git/nohub")
	p.ends(run.Error, "isn't a checkout of a GitHub repo", "--remove", "git/nohub")
	p.vars = map[string]string{"HOME": p.home, "HOPPER_NOW": "soon"}
	p.ends(run.Error, "HOPPER_NOW must be a time", "--all")
	p.vars = nil
	p.ends(run.Error, "set HOME", "--all")
	t.Setenv("PATH", "/nowhere")
	p.ends(run.Error, noGH, "--all")
}

// hopper worktree hands it over.
func TestPruneIsACommand(t *testing.T) {
	p := newGrove(t)
	p.want("prune --nope", run.Usage, "", "hopper: unknown option for worktree prune: --nope (see hopper worktree --help)\n")
}

func TestPruneArguments(t *testing.T) {
	for args, want := range map[string]string{
		"o/app --all": "not both", "o/app o/web": "takes one owner/repo", "app": "takes owner/repo: app", "--older-than": "needs a value",
		"--older-than 0h": "takes hours or days", "--older-than 24": "takes hours or days", "--yes": "unknown option for worktree prune: --yes",
		"--remove": "needs the path", "--remove --json": "needs the path", "--remove a --all": "--remove takes one worktree: no repo",
		"--remove a --remove b": "run it once for each", "--json --report": "--report lists every repo", "--all --install": "--install goes on its own",
		"--older-than 2d --uninstall": "--uninstall goes on its own", "--install --uninstall": "use only one of", "--dry-run": "goes with --install",
	} {
		if _, err := readPruneArgs(strings.Fields(args)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", args, err, want)
		}
	}
	for text, want := range map[string]time.Duration{"": 24 * time.Hour, "--older-than 3h": 3 * time.Hour, "--older-than 2d": 48 * time.Hour} {
		if a, err := readPruneArgs(strings.Fields(text)); err != nil || a.older != want {
			t.Errorf("%q: got %s, %v", text, a.older, err)
		}
	}
}

func TestHuman(t *testing.T) {
	for size, want := range map[int64]string{
		0: "0 KB", 1: "1 KB", 4096: "4 KB", 1<<20 - 1: "1024 KB", 1 << 20: "1 MB", 5<<19 + 1: "3 MB", 1 << 30: "1 GB", 3 << 29: "1.5 GB", 3 << 30: "3 GB",
	} {
		if got := human(&size); got != want {
			t.Errorf("%d: got %s, want %s", size, got, want)
		}
	}
	if got := human(nil); got != "size unknown" {
		t.Errorf("got %s", got)
	}
}

func TestPruneReport(t *testing.T) {
	const log, notified = ".local/state/hopper/events.jsonl", ".local/state/hopper/prune.notified"
	p := newGrove(t)
	p.now = time.Date(2026, 5, 4, 9, 0, 0, 0, time.UTC)
	p.vars["HOPPER_NOW"] = strconv.FormatInt(time.Now().Unix(), 10) // only for what is idle
	p.ends(run.OK, "2026-05-04T09:00:00Z nothing to prune\n", "--report")
	if p.has(log) {
		t.Error("it recorded nothing to prune")
	}
	p.wt("x")
	p.wt("y")
	p.ends(run.OK, "2026-05-04T09:00:00Z 2 worktrees, ", "--report")
	if !strings.HasSuffix(p.out.String(), ", merged and idle\n") || p.read(notified) != "2026-05-04T09:00:00Z\n" {
		t.Errorf("got %q, %q", &p.out, p.read(notified))
	}
	if line := p.read(log); !strings.Contains(line, `"kind":"prunable","repo":null,"ref":null,"text":"2 worktrees, `) || !strings.Contains(line, `"notify":true`) {
		t.Errorf("recorded %s", line)
	}
	for last, again := range map[string]bool{
		"2026-05-03T14:00:00Z\n": false, "2026-05-03T12:00:00Z\n": true, "2026-05-04T09:00:01Z\n": true, "zzz\n": true, "": true,
	} {
		p.remove(log)
		p.write(notified, last)
		if code := p.run("--report"); code != run.OK || p.has(log) != again {
			t.Errorf("after %q: exit %d, recorded: %v", last, code, p.has(log))
		}
	}
	p.remove(notified)
	p.write(notified+"/x", "")
	p.ends(run.OK, "hopper: couldn't write "+p.home+"/"+notified+", so the next report may notify again; check its permissions.\n", "--report")
}

func TestAgentOnLinux(t *testing.T) {
	p := newGrove(t)
	p.program("uname", "echo Linux")
	p.program("jq", "")
	p.ends(run.Error, "can't tell where hopper is installed", "--install")
	p.vars["HOPPER_HOME"] = "/opt/hopper"
	cron := "launchd is macOS only. Add this line with crontab -e:\n0 9 * * * PATH=/opt/hopper/bin:" + p.home + "/bin:/usr/sbin:/usr/bin:/bin " +
		"/opt/hopper/bin/hopper worktree prune --report >>" + p.home + "/.local/state/hopper/prune.log 2>&1\n"
	p.ends(run.OK, cron, "--install", "--dry-run")
	if p.has(".local") {
		t.Error("a dry run made something")
	}
	p.ends(run.OK, cron, "--install")
	if !p.has(".local/state/hopper") {
		t.Error("cron's shell can't open the log")
	}
	p.ends(run.Nothing, "delete the line with", "--uninstall")
	p.remove(".local")
	p.write(".local", "a file")
	p.ends(run.Error, "check its permissions", "--install")
	p.vars = map[string]string{"HOPPER_HOME": "/opt/hopper"}
	p.ends(run.Error, "set HOME", "--install")
	p.remove("bin/jq")
	p.tools("sh")
	p.ends(run.Error, "hopper: jq isn't on PATH; install it first.\n", "--install")
}

func TestAgentOnAMac(t *testing.T) {
	p := newGrove(t)
	p.vars["HOPPER_HOME"] = "/opt/hopper"
	p.program("jq", "")
	p.program("uname", "echo Darwin")
	p.program("launchctl", `cd '`+p.home+`'; echo "$1" >>calls; [ "$1" != print ] && [ ! -e fail ] && echo "$1 done"`)
	p.ends(run.Nothing, "hopper: the prune agent isn't installed.\n", "--uninstall")
	p.ends(run.OK, "<string>worktree</string><string>prune</string><string>--report</string>", "--install", "--dry-run")
	if plist := p.out.String(); p.has("calls") || p.has("Library") || !strings.Contains(plist, "<key>Hour</key><integer>9</integer>") ||
		strings.Contains(plist, "RunAtLoad") {
		t.Errorf("a dry run gave %s", plist)
	}
	file := p.home + "/Library/LaunchAgents/com.github.holtonma.hopper.prune.plist"
	p.ends(run.OK, "installed "+file+": hopper worktree prune --report every day at 9:00", "--install")
	if p.stderr.String() != "bootstrap done\n" || p.read("calls") != "bootout\nprint\nbootstrap\n" {
		t.Errorf("launchctl did %q and said %q", p.read("calls"), &p.stderr)
	}
	p.ends(run.OK, "removed "+file+"\n", "--uninstall")
	p.write("fail", "")
	p.ends(run.Error, "launchctl couldn't load "+file, "--install")
	if os.Geteuid() != 0 {
		p.mode(filepath.Dir(file), 0o555)
		p.ends(run.Error, "can't remove "+file, "--uninstall")
		p.mode(filepath.Dir(file), 0o777)
	}
}

func TestText(t *testing.T) {
	size := int64(5000)
	p := &pruner{items: []*item{
		{path: "/b", repo: "o/b", checkout: "/b", main: true, reasons: []string{"the main checkout"}},
		{path: "/b-1", repo: "o/b", checkout: "/b", branch: "one", reasons: []string{"x", "y"}},
		{path: "/b-2", repo: "o/b", checkout: "/b", why: "merged into main", size: &size},
		{path: "/a-1", repo: "o/a", checkout: "/a", branch: "\xff", why: "PR #1 merged", size: &size},
	}}
	want := "o/a  /a\n  removable  /a-1  (\uFFFD)  PR #1 merged, 5 KB\n" +
		"o/b  /b\n  removable  /b-2  (detached)  merged into main, 5 KB\n  kept       /b-1  (one)  x; y\n" +
		"Can be removed: 2 worktrees, 10 KB. Nothing was removed; hopper worktree prune --remove PATH removes one.\n"
	if got := p.text(); got != want {
		t.Errorf("got %s", got)
	}
	p.items = p.items[:2]
	if got := p.text(); !strings.HasSuffix(got, "Nothing can be removed.\n") {
		t.Errorf("got %s", got)
	}
	keys := p.items[0].public().Keys()
	if !slices.Equal(keys, strings.Fields("path repo checkout branch head issue main missing removable reasons why size removed branch_deleted note error")) {
		t.Errorf("the keys are %q", keys)
	}
}
