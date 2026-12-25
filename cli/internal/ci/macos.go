package ci

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

// MacTests is the list of the shell tests that are about Macs, which an ordinary pull request runs on one.
const MacTests = "test/macos-tests"

// testLine is a bats test's first line, as scripts/test reads it (test_names there).
var testLine = regexp.MustCompile(`^[[:blank:]]*@test[[:blank:]]+(.*[^[:blank:]])[[:blank:]]+\{(.*)$`)

func macosCommand(root, out string, env run.Env) int {
	lines, err := macTests(root)
	if err != nil {
		return say(env, run.Error, err.Error())
	}
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")+"\n"), 0o666); err != nil {
		return say(env, run.Error, "couldn't write the list of Mac tests to "+out+"; name a file in a folder that exists.")
	}
	note(env, fmt.Sprintf("%d Mac tests from %s.", len(lines), MacTests))
	return run.OK
}

// macTests reads test/macos-tests and returns its tests as HOPPER_RETRY_TESTS has them: FILE, a tab, NAME. In the
// list, # starts a comment, FILE alone is every test in it, and FILE, a tab and NAME is one test. A name that isn't
// in its file exactly once is an error, so the list can't name a test that is gone.
func macTests(root string) ([]string, error) {
	text, err := os.ReadFile(filepath.Join(root, MacTests))
	if err != nil {
		return nil, fmt.Errorf("can't read %s; it lists the tests that an ordinary pull request runs on a Mac", MacTests)
	}
	var tests []string
	seen := map[string]bool{}
	for i, line := range strings.Split(strings.ReplaceAll(string(text), "\r", ""), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		file, name, one := strings.Cut(line, "\t")
		where := fmt.Sprintf("%s line %d", MacTests, i+1)
		if !strings.HasPrefix(file, "test/") || !strings.HasSuffix(file, ".bats") || path.Clean(file) != file {
			return nil, fmt.Errorf("%s names %q; name a bats file as test/DIR/FILE.bats", where, file)
		}
		names, err := testNames(filepath.Join(root, file))
		if err != nil {
			return nil, fmt.Errorf("%s names a test file that isn't there: %s", where, file)
		}
		count := map[string]int{}
		for _, n := range names {
			count[n]++
		}
		wanted := names
		if one {
			wanted = []string{name}
		}
		if len(wanted) == 0 {
			return nil, fmt.Errorf("%s names %s, which has no tests", where, file)
		}
		for _, n := range wanted {
			if count[n] != 1 {
				return nil, fmt.Errorf("%s names a test that isn't in %s exactly once: %s", where, file, n)
			}
			if entry := file + "\t" + n; !seen[entry] {
				seen[entry] = true
				tests = append(tests, entry)
			}
		}
	}
	if len(tests) == 0 {
		return nil, fmt.Errorf("%s names no tests; name some, as scripts/test would otherwise run them all", MacTests)
	}
	return tests, nil
}

// testNames returns the names of a bats file's tests, in order.
func testNames(file string) ([]string, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(strings.ReplaceAll(string(text), "\r", ""), "\n") {
		if m := testLine.FindStringSubmatch(line); m != nil {
			name := m[1]
			if name != "" && (name[0] == '"' || name[0] == '\'') {
				name = name[1:]
			}
			if name != "" && (name[len(name)-1] == '"' || name[len(name)-1] == '\'') {
				name = name[:len(name)-1]
			}
			names = append(names, name)
		}
	}
	return names, nil
}

// bashParse runs the Mac's /bin/bash -n, bash 3.2, on every shell script that isn't a bats file: those that
// scripts/lint finds, by their extension or a shebang ending in sh.
func bashParse(ctx context.Context, root string, env run.Env) int {
	list, err := git(ctx, root, "ls-files", "-z", "-co", "--exclude-standard") // paths as they are, unquoted
	if err != nil {
		return say(env, run.Error, "git couldn't list the files to parse; check the checkout and try again.")
	}
	parsed, failed := 0, 0
	for _, file := range strings.Split(list, "\x00") {
		if file == "" || !script(filepath.Join(root, file)) {
			continue
		}
		var stderr bytes.Buffer
		_, err := proc.Run(ctx, proc.Cmd{Name: "/bin/bash", Args: []string{"-n", file}, Dir: root, Stderr: &stderr, Timeout: gitTime})
		parsed++
		if err != nil {
			failed++
			_, _ = fmt.Fprintf(env.Stderr, "%s", stderr.String())
			note(env, bashProgram+" can't parse "+file+" (above).")
		}
	}
	if failed > 0 {
		return say(env, run.Error, fmt.Sprintf("%d of %d scripts don't parse with %s; fix them.", failed, parsed, bashProgram))
	}
	return say(env, run.OK, fmt.Sprintf("%s parsed all %d scripts.", bashProgram, parsed))
}

// bashProgram is the bash that parses the scripts: the system's, which on a Mac is bash 3.2.
const bashProgram = "/bin/bash"

// script says whether a file is a shell script, and not a bats file.
func script(file string) bool {
	switch filepath.Ext(file) {
	case ".bats":
		return false
	case ".sh", ".bash":
		return true
	}
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 256)
	n, _ := f.Read(head)
	first, _, _ := strings.Cut(string(head[:n]), "\n")
	return strings.HasPrefix(first, "#!") && strings.HasSuffix(strings.TrimRight(first, " \r"), "sh")
}
