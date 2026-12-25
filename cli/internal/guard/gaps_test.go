package guard

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The gaps that the first Go version left (#263).

func (w *world) link(name, target string) {
	w.t.Helper()
	name = filepath.Join(w.home, name)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Symlink(target, name); err != nil {
		w.t.Fatal(err)
	}
}

// After a ; or in a block, the folder's own git settings and links still count.
func TestFolderAfterSemicolon(t *testing.T) {
	w := newWorld(t)
	w.git("solo", "config", "url.https://github.com/o/app.git.pushInsteadOf", "https://github.com/o/solo.git")
	w.link("plain/link", w.home+"/.local/state/hopper/trains/o/app/enabled")
	w.file("plain/sub/x", "")
	w.file("solo/sub/x", "")
	w.file("plain/real", "")
	for _, shape := range []string{
		"git status; %s", "git status\n%s", "{ %s; }", "if true; then %s; fi", "for x in 1; do %s; done", "(%s)", "true & %s", "diff <(true) x; %s",
		"cd nowhere && make; %s", "cd \"$X\" && make; %s", "(cd sub && make); %s", "cd nowhere; %s", "bash -c 'true; %s'", "x=$(true; %s)",
	} {
		w.refuses([]verdict{
			{"solo", fmt.Sprintf(shape, "git push https://github.com/o/solo.git main"), "(o/app)"},
			{"plain", fmt.Sprintf(shape, "echo x > ./link"), sayTrains},
			{"plain", fmt.Sprintf(shape, "echo x > link"), sayTrains},
		})
		w.allows([]verdict{
			{"plain", fmt.Sprintf(shape, "echo x > ./real"), ""},
			{"plain", fmt.Sprintf(shape, "git push https://github.com/o/solo.git main"), ""},
			{"feature", fmt.Sprintf(shape, "git push origin feature"), ""},
		})
	}
	for _, shape := range []string{"cd ~/plain && date; %s", "cd ../plain; %s", "cd ~/plain || exit 1; %s", "cd ~/plain && date || true; %s", "cd ~/plain; { %s; }"} {
		w.refuses([]verdict{{"app", fmt.Sprintf(shape, "echo x > ./link"), sayTrains}})
		w.allows([]verdict{{"app", fmt.Sprintf(shape, "echo x > ./real"), ""}})
	}
	w.refuses([]verdict{
		{".local", "true; rm -rf state", sayTrains},
		{"solo", "git status; git push origin main", "unknown repo"}, // as before
		{"app", "cd ~/solo; git push origin main", "unknown repo"},
	})
}

// Where the commands certainly run is never only a guess, or a rule that skips guesses would say nothing.
func TestPlaces(t *testing.T) {
	w := newWorld(t)
	w.file("solo/sub/x", "")
	w.link("plain/there", w.home+"/solo/sub")
	c := &checker{folders: folders{home: w.home, state: w.home + "/s", trains: w.home + "/s/hopper/trains"}}
	for command, want := range map[string]string{
		"true": "app", "true && x": "app", "true; x": "app", "{ true; }": "app",
		"cd ../solo": "solo", "cd ../solo && x": "solo", "cd ../solo; x": "solo", "cd ../solo || exit; x": "solo", "cd ../solo; { x; }": "solo", "cd; x": ".",
		"cd nowhere && x": "", "cd $X; x": "", "cd a b; x": "", "! cd ../solo; x": "", "cd ../solo & x": "", "cd ../solo | x": "", "x; cd ../solo": "", "(cd ../solo); x": "",
		"cd ../solo; cd ../app; x": "", "cd ../solo && x & y": "", "eval 'cd x'; y": "", "cd ../plain/there/..; x": "plain solo",
	} {
		for _, s := range parse(command, w.home, w.home+"/s", nil) {
			var steps []step
			for _, cmd := range s.commands {
				steps = append(steps, step{command: cmd, calls: resolveCalls(cmd.words, cmd.assigns)})
			}
			certain := []string{}
			for _, p := range c.places(s, steps, w.home+"/app") {
				if p.guess {
					continue
				}
				name := ""
				if p.dir != "" {
					var err error
					if name, err = filepath.Rel(w.home, p.dir); err != nil {
						t.Fatal(err)
					}
				}
				certain = append(certain, name)
			}
			slices.Sort(certain)
			if len(certain) == 0 || strings.Join(certain, " ") != want {
				t.Errorf("%q: want %q, got %q", command, want, certain)
			}
			if found := c.places(s, steps, ""); len(found) != 1 || found[0] != (place{}) {
				t.Errorf("%q in an unknown folder: got %v", command, found)
			}
		}
	}
}

// The system follows a link before the .. after it; a shell's cd doesn't.
func TestDotsAfterLinks(t *testing.T) {
	w := newWorld(t)
	const trains, records = ".local/state/hopper/trains/o/", ".claude/plans/rex-pair-reviews/"
	w.file(trains+"web/x", "")
	w.file(records+"x/y/r.json", "")
	w.file("plain/deep/er/x", "")
	w.link("plain/project", w.home+"/"+trains+"web")
	w.link("plain/relative", "../"+trains+"web")
	w.link("plain/twice", "relative")
	w.link("plain/recs", w.home+"/"+records+"x/y")
	w.link("plain/in", "deep/er")
	for _, name := range []string{"project", "relative", "twice"} {
		w.refuses([]verdict{
			{"plain", "echo x > " + name + "/../app/enabled", sayTrains},
			{"plain", "tee ./" + name + "/../app/new", sayTrains},
			{"plain", "rm ~/plain/" + name + "/../app/enabled", sayTrains},
			{"plain", "cat " + name + "/../app/enab*", sayTrains},
			{"plain", "rm -rf " + name + "/../..", sayTrains},
			{"plain", "true; echo x > " + name + "/../app/enabled", sayTrains},
			{"plain", "tool --out=" + name + "/../app/x", sayTrains},
		})
		if code, stderr := w.tool("Write", "plain", map[string]any{"file_path": w.home + "/plain/" + name + "/../app/stop"}); code == 0 || !strings.Contains(stderr, sayTrains) {
			t.Errorf("Write through %s: got %d and %q", name, code, stderr)
		}
	}
	w.refuses([]verdict{
		{"plain", "echo x > recs/../r.json", sayRecords},
		{"plain", "echo x > in/../../" + trains + "x", sayTrains}, // only when the text is shortened first
		{"plain", "cd project/.. && echo x > app/enabled", sayTrains},
	})
	w.allows([]verdict{
		{"plain", "echo x > in/../er/x", ""}, {"plain", "cat in/../e*/x", ""}, {"plain", "rm in/../*/x", ""},
		{"plain", "echo x > project/../../../../../../plain/x", ""},
	})
}

func TestResolve(t *testing.T) {
	w := newWorld(t)
	w.file("a/b/c/x", "")
	w.link("to", "a/b")
	w.link("abs", w.home+"/a/b/c")
	w.link("loop", "loop")
	w.link("gone", "a/new/file")
	for name, want := range map[string]string{
		"/to/../x": "/a/x", "/to/c/../../x": "/a/x", "/abs/..": "/a/b", "/a/./b//c/": "/a/b/c", "/none/../x": "/x", "/gone": "/a/new/file", "/loop/x": "/loop/x",
		"/to/c/nothing/here": "/a/b/c/nothing/here",
	} {
		if got := resolve(w.home + name); got != w.home+want {
			t.Errorf("%s: want %s, got %s", name, w.home+want, got)
		}
	}
	if got := resolve("/../.."); got != "/" {
		t.Errorf("above the top: got %s", got)
	}
	t.Chdir(w.home)
	if got := resolve("to/../x"); got != w.home+"/a/x" {
		t.Errorf("a relative path: got %s", got)
	}
}

// A pull request in a variable: its address can lead to another repo.
func TestPullInVariable(t *testing.T) {
	w := newWorld(t)
	const url = "https://github.com/o/app/pull/5"
	for _, command := range []string{
		"url=" + url + ` && gh pr merge "$url"`, "url=" + url + " && gh pr merge $url --squash", "export url=" + url + ` && gh pr merge --auto "${url}"`,
		"true && url=" + url + ` && gh pr merge "$url"`, "url=5; url=" + url + `; gh pr merge "$url" -R o/solo`, "for u in 5 " + url + `; do gh pr merge "$u" -R o/solo; done`,
		"url='" + url + "'\ngh pr merge \"$url\" -R o/solo", "A='5 -R o/app' && gh pr merge $A", "url=" + url + ` && echo "$(gh pr merge "$url")"`,
		"A=' -R ' && B=o/app && gh pr merge 5$A$B", "url=" + url + `; if true; then gh pr merge "$url" -R o/solo; fi`, "N=5; gh pr merge \"https://github.com/o/app/pull/$N\"",
	} {
		w.refuses([]verdict{{"solo", command, "(o/app)"}})
	}
	for _, command := range []string{
		`gh pr merge "$N"`, "gh pr merge $N", `gh pr merge "$(gh pr view --json number -q .number)"`, `N=$(cat n) && gh pr merge "$N"`, `N=5 && read N && gh pr merge "$N"`, `N=5 && N+=6 && gh pr merge "$N"`,
		`N=(5) && gh pr merge "$N"`, `N=5 && unset N && gh pr merge "$N"`, `N=5 && : ${N:=x} && gh pr merge "$N"`, `gh pr merge "${N%/}"`, `gh pr merge "https://$X"`, `gh pr merge "h$X"`,
		`gh pr merge 5 "--$F"`, `gh pr merge 5 -d"$F"`, "gh pr merge 5 $FLAGS", "echo 5 | xargs gh pr merge -R o/solo", "stdin=5; echo 5 | xargs gh pr merge -R o/solo", `gh pr merge "$N" -R o/solo`,
		"A='*' && gh pr merge $A", "IFS=x && N=5 && gh pr merge $N",
		// What the command sets isn't certainly what the variable holds.
		"N=5; eval 'N=" + url + `'; gh pr merge "$N" -R o/solo`, `N=5; . ./pr.env; gh pr merge "$N" -R o/solo`, `N=5 gh pr merge "$N"`, `false && N=5; gh pr merge "$N" -R o/solo`,
		`false && N=5; [[ a ]] && gh pr merge "$N" -R o/solo`, `false && N=5 || gh pr merge "$N"`, `(N=5); gh pr merge "$N" -R o/solo`, `N=5 | true; gh pr merge "$N" -R o/solo`,
		`N=5 & gh pr merge "$N" -R o/solo`, `gh pr merge "$N" -R o/solo; N=5`, `N=5; bash -c 'gh pr merge "$N" -R o/solo'`, `N=5; { . ./x; }; gh pr merge "$N" -R o/solo`,
		`if true; then N=5; fi; gh pr merge "$N" -R o/solo`, `for n in $(seq 3); do gh pr merge "$n" -R o/solo; done`, `for n in 5; do :; done; gh pr merge "$n" -R o/solo`,
		`for n in *; do gh pr merge "$n" -R o/solo; done`, `for n; do gh pr merge "$n" -R o/solo; done`, `for ((n=1; n<3; n++)); do gh pr merge "$n" -R o/solo; done`,
		`[ -n "$N" ] || N=5; export N; gh pr merge "$N" -R o/solo`, `false && N=5; export N; gh pr merge "$N" -R o/solo`, `export N; gh pr merge "$N" -R o/solo; N=5`,
		`N=5; printf -vN %s x; gh pr merge "$N" -R o/solo`, `N=5; read -r 'N?which '; gh pr merge "$N" -R o/solo`, `u=x; declare -n N=u; gh pr merge "$N" -R o/solo`, `N=5; declare -n r=N; r=x; gh pr merge "$N" -R o/solo`,
		`select n in 5; do gh pr merge "$n" -R o/solo; done`, `for a b in 1 2; do gh pr merge "$a" -R o/solo; done`, `for n in {a,b}{1,2,3}{1,2,3}; do gh pr merge "$n" -R o/solo; done`,
	} {
		w.refuses([]verdict{{"solo", command, "its number out"}})
	}
	w.refuses([]verdict{{"app", `gh pr merge "$N"`, merging}})
	w.allows([]verdict{
		{"solo", `N=5 && gh pr merge "$N"`, ""},
		{"solo", "N=5 && gh pr merge $N --squash", ""},
		{"solo", `true && N=5 && gh pr merge "$N"`, ""},
		{"solo", `N=5; gh pr merge "$N" -R o/solo`, ""},
		{"solo", `N=5; if true; then gh pr merge "$N" -R o/solo; fi`, ""},
		{"solo", `N=5; echo y | gh pr merge "$N" -R o/solo`, ""},
		{"solo", `. ./env.sh; N=5; gh pr merge "$N" -R o/solo`, ""},
		{"solo", "F='--squash --auto' && gh pr merge 5 $F", ""},
		{"solo", "F= && gh pr merge 5 $F", ""},
		{"solo", `url=https://github.com/o/solo/pull/5 && gh pr merge "$url"`, ""},
		{"app", `for n in 5 6; do gh pr merge "$n" -R o/solo; done`, ""},
		{"solo", `gh pr merge "#$N"`, ""},
		{"solo", `N=5; export N; gh pr merge "$N" -d -R o/solo`, ""},
		{"solo", `for d in 5 6; do gh pr merge "$d" -d -R o/solo; done`, ""},
		{"solo", `gh pr merge "#$(gh pr view --json number -q .number)" --squash`, ""},
		{"solo", `gh pr merge "feature-$X"`, ""},
		{"solo", `gh pr merge "https://github.com/o/solo/pull/$N"`, ""},
		{"solo", `gh pr merge 5 --body "$B" -t "$T" --subject="$S" -b"$B"`, ""},
		{"solo", `"$X" pr merge "$N"`, ""},
		{"solo", `gh pr view "$N"`, ""},
	})
	// A variable that is followed must not make a push look safe.
	w.refuses([]verdict{{"feature", `B=feature; git push origin "$B"`, pushing}, {"feature", `B=feature && git push origin "$B"`, pushing}})
}

func TestExpand(t *testing.T) {
	sc := scope{followed: map[string]bool{"A": true, "B": true, "M": true, "C": true}, values: values{
		"A": {plain("1"), plain("2")}, "B": {plain(" x y ")}, "M": slices.Repeat([]word{plain("m")}, maxLists+1), "D": {plain("d")},
	}}
	for text, want := range map[string]string{
		`f "$A"`: "f|1, f|2", `f $A-$A`: "f|1-1, f|2-2", `f a$B"b"`: "f|a|x|y|b", `f "a${B}b"`: "f|a x y b", `f $M`: "f|$M", `f $C`: "f|$C", `f $D`: "f|$D", `f '' "$A"`: "f||1, f||2",
	} {
		var got []string
		for _, list := range sc.expand(parse(text, "/h", "/s", nil)[0].commands[0].words) {
			var texts []string
			for _, w := range list {
				texts = append(texts, w.text)
			}
			got = append(got, strings.Join(texts, "|"))
		}
		if strings.Join(got, ", ") != want {
			t.Errorf("%s: want %q, got %q", text, want, got)
		}
	}
}

// Running a deploy again: GitHub says which workflow a run belongs to.
func TestRerun(t *testing.T) {
	w := newWorld(t)
	asked := w.home + "/asked"
	w.file("gh", "#!/bin/sh\necho \"$*\" >>'"+asked+`'
case "$2" in
  repos/o/app/actions/runs/5) echo .github/workflows/pages.yml@refs/heads/main ;;
  repos/o/app/actions/runs/7) echo .github/workflows/ci.yml ;;
  repos/o/app/actions/runs/8) echo dynamic/pages/pages-build-deployment ;;
  *) echo 'HTTP 404' >&2; exit 1 ;;
esac
`)
	if err := os.Chmod(w.home+"/gh", 0o755); err != nil {
		t.Fatal(err)
	}
	w.env["HOPPER_GH"] = w.home + "/gh"
	calls := func() int {
		text, err := os.ReadFile(asked)
		if os.IsNotExist(err) {
			return 0
		}
		if err == nil {
			err = os.Remove(asked)
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(text), "\n")
	}
	w.allows([]verdict{{"app", "gh run rerun 5", ""}, {"app", "$GH run rerun 5", ""}}) // no block text starts a workflow
	// A file with such a name is a commit to the default branch, as before.
	const commit = "gh api -X PUT repos/o/app/contents/.github/actions/runs/7/rerun -f message=m"
	w.refuses([]verdict{{"app", commit, writing}})
	if n := calls(); n != 0 {
		t.Errorf("without a workflow that deploys, GitHub was asked %d times", n)
	}
	w.file(".local/state/hopper/trains/o/app/block", "gh workflow run pages.yml -R o/app -f\n")
	const deploys = "deploys of release-train repos"
	for _, command := range []string{
		"gh run rerun 5", "gh run rerun --failed 5", "gh run rerun -d 5", "gh run rerun 5 -R o/app", "gh run rerun 5 -dR o/app", "gh -R o/app run rerun 5", "gh run -R o/app rerun 5", "N=5; gh run rerun $N",
		"true; gh run rerun 5", `for n in 7 5; do gh run rerun "$n"; done`, "gh api -X POST repos/o/app/actions/runs/5/rerun", "gh api --method POST repos/o/app/actions/runs/5/rerun-failed-jobs",
		`gh run "$WHAT" 5`, `"$GH" run rerun 5`,
	} {
		w.refuses([]verdict{{"app", command, deploys}})
	}
	w.refuses([]verdict{
		{"app", commit, writing}, {"app", `export ID; gh run rerun "$ID"; ID=7`, sayRun},
		{"app", "$GH run rerun 5", sayProgram}, {"app", "echo 'gh run rerun 5' | bash", sayText}, {"app", `bash -c "$X" # gh api runs/5/rerun`, sayText},
	})
	w.allows([]verdict{{"app", "$PY -m pytest --reruns 3", ""}})
	calls()
	w.refuses([]verdict{{"app", "gh run rerun 7; gh run rerun 7; gh run rerun 5", deploys}})
	if n := calls(); n != 2 {
		t.Errorf("GitHub was asked %d times about two runs", n)
	}
	for _, command := range []string{
		"gh run rerun 8", "gh run rerun 404", "gh run rerun", "gh run rerun x", `gh run rerun "$ID"`, "gh run rerun $ID", "gh run rerun 7 $FLAGS", "gh run rerun --job 7", "gh run rerun 7 --job=1", "gh run rerun -j 7",
		"gh run rerun -dj7", "gh run rerun 7 -R app", "gh api -X POST repos/o/app/actions/jobs/7/rerun", `gh api -X POST "repos/o/app/actions/runs/$ID/rerun"`,
		`gh api -X POST "repos/o/app/actions/runs/$(echo a/b)/rerun-failed-jobs"`, "gh api -X POST 'repos/{owner}/{repo}/actions/runs/7/rerun'",
	} {
		w.refuses([]verdict{{"app", command, sayRun}})
	}
	// In a folder that can't be told, the run may be one of the repo that deploys.
	for _, command := range []string{
		`cd "$X" && gh run rerun 7`, `cd "$X"; gh run rerun 7`, "cd nowhere && gh run rerun 7", "true; cd ../app; gh run rerun 7", "cd ../app & gh run rerun 7", "env -C ../app gh run rerun 7",
		"rex send p 'cd ~/app && gh run rerun 5'", "env -C ../app hopper slot run -- gh run rerun 7", "sudo -D ../app hopper slot run -- gh run rerun 7",
	} {
		w.refuses([]verdict{{"solo", command, sayRun}})
	}
	w.refuses([]verdict{{"solo", "cd ../app; gh run rerun 5", deploys}, {"solo", "cd ../app || exit 1; gh run rerun 5", deploys}, {"solo", "cd ../app && gh run rerun 5", deploys}})
	w.allows([]verdict{
		{"app", "gh run rerun 7", ""},
		{"app", "gh run rerun 7 --failed -R o/app", ""},
		{"app", "git status; gh run rerun 7", ""},
		{"app", "gh api -X POST repos/o/app/actions/runs/7/rerun-failed-jobs", ""},
		{"app", "for n in 7; do gh run rerun $n; done", ""},
		{"solo", "cd ../app; gh run rerun 7", ""},
		{"solo", "gh run rerun 5", ""},
		{"solo", "git status; gh run rerun 5", ""},
		{"app", "cd ../solo; gh run rerun 5", ""},
		{"app", "gh run rerun 5 -R o/solo", ""},
		{"app", "gh run view 5", ""},
		{"app", "gh run", ""},
		{"app", "gh api repos/o/app/actions/runs/5/rerun", ""},
		{"app", `"$X" run rerun 8`, ""},
		{"app", `"$X" run rerun x`, ""},
		{"plain", "gh api -X POST repos/o/solo/actions/runs/5/rerun", ""},
		{"app", `gh api -X POST "repos/o/app/actions/runs/$ID/cancel"`, ""},
	})
	w.env["HOPPER_GH"] = w.home + "/no-such-gh"
	w.refuses([]verdict{{"app", "gh run rerun 7", sayRun}})
}
