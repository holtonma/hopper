package train

import (
	"math/rand/v2"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// shellMatches asks bash's case, pair after pair, whether each text matches the pattern before it.
func shellMatches(t *testing.T, pairs []string) []bool {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "bash", append([]string{"-c", `
		while [ $# -gt 0 ]; do
			case "$2" in $1) echo yes ;; *) echo no ;; esac
			shift 2
		done`, "_"}, pairs...)...)
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var all []bool
	for line := range strings.Lines(string(out)) {
		all = append(all, line == "yes\n")
	}
	return all
}

func TestGlobIsTheShells(t *testing.T) {
	var pairs []string
	for _, tt := range [][]string{
		{"app/auth/*", "app/auth/a/b.rb", "app/auth/", "app/auth", "xapp/auth/a"},
		{"*", "", "a/b", ".hidden"}, {"**/x", "a/b/x", "x", "/x"}, {"a?c", "abc", "a/c", "ac"},
		{"[ab]x", "ax", "cx"}, {"[!ab]x", "ax", "cx"}, {"[^ab]x", "ax", "cx", "^x"}, {"[a-c]", "b", "d", "-"}, {"[]a]", "]", "a", "b"},
		{"[a", "[a", "a"}, {"[a-]", "-", "a", "b"}, {`\*`, "*", "a"}, {`a\b`, "ab", `a\b`}, {`[\]]`, "]", `\`}, {"[[:digit:]]", "5", "a"},
		{"[[:alpha:][:space:]]", "a", " ", "5"}, {"[[:upper:]]", "A", "a"}, {"[[:lower:]]", "A", "a"}, {"[[:alnum:]]", "A", "_"},
		{"[[:punct:]]", "_", "a"}, {"*.lock", "a/b.lock", "lock"}, {"", "", "a"}, {"a*b*c", "a1b2c", "abcb", "abc"}, {"[!]]", "]", "a"},
	} {
		for _, text := range tt[1:] {
			pairs = append(pairs, tt[0], text)
		}
	}
	random := rand.New(rand.NewPCG(1, 2))
	some := func(from []string, most int) string {
		text := ""
		for range random.IntN(most) {
			text += from[random.IntN(len(from))]
		}
		return text
	}
	for range 2000 {
		pairs = append(pairs, some([]string{"a", "b", "c", "/", "*", "?", "[ab]", "[!a]", "[a-c]"}, 6), some([]string{"a", "b", "c", "/", "-"}, 6))
	}
	for i, want := range shellMatches(t, pairs) {
		if got := matchGlob(parseGlob(pairs[2*i]), []rune(pairs[2*i+1])); got != want {
			t.Errorf("%q matches %q: %v, but the shell says %v", pairs[2*i], pairs[2*i+1], got, want)
		}
	}
}

func TestPathMatches(t *testing.T) {
	if !pathMatches("aéc", []string{"a?c"}) {
		t.Error("? is one character, not one byte")
	}
	patterns := []string{"db/*", "x"}
	var got []bool
	for _, path := range []string{"db/a/b", "a/db/c", "a\nx", "a\tdb/c", "a\nb", "db/a\nb"} {
		got = append(got, pathMatches(path, patterns))
	}
	if want := []bool{true, false, true, true, false, true}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
