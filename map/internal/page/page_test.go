package page

import (
	"io/fs"
	"regexp"
	"testing"
)

// Text from the board and the events log must never become markup or code, and the page must
// load nothing from outside.
var banned = regexp.MustCompile(`(?i)innerHTML|outerHTML|insertAdjacentHTML|document\.write|setHTMLUnsafe|createContextualFragment|\beval\b|new Function|srcdoc|\bon[a-z]+=|https?://|["'(]//|@import`)

func TestThePageIsSafe(t *testing.T) {
	names, err := fs.Glob(Files, "*")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 3 {
		t.Errorf("the page has %q, want 3 files", names)
	}
	for _, name := range names {
		data, err := Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if found := banned.FindString(string(data)); found != "" {
			t.Errorf("%s uses %q; set text with textContent, and load nothing from outside", name, found)
		}
	}
	for _, bad := range []string{`el.innerHTML = x`, `<a onclick="x">`, `url(//cdn.example.com/f)`, `src="https://x"`, `eval(x)`} {
		if !banned.MatchString(bad) {
			t.Errorf("the check misses %q", bad)
		}
	}
}
