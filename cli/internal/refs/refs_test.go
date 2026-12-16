package refs

import (
	"errors"
	"strings"
	"testing"
)

func TestValidRepo(t *testing.T) {
	for repo, want := range map[string]bool{
		"o/app": true, "O-1/a.b_c": true, "": false, "app": false, "/b": false, "a/": false, "a/b/c": false,
		"a/b c": false, "a/b#1": false, "a/b\n": false, "é/b": false,
	} {
		if got := ValidRepo(repo); got != want {
			t.Errorf("ValidRepo(%q) = %v", repo, got)
		}
	}
}

func TestParse(t *testing.T) {
	here := func() (string, error) { return "o/here", nil }
	nowhere := func() (string, error) { return "", errors.New("not a repo") }
	wrong := func(text string) string { return "not an issue ref: " + text + " (use 12, #12 or owner/repo#12)" }
	tests := []struct {
		text    string
		current func() (string, error)
		want    string
		err     string
	}{
		{"12", here, "o/here#12", ""},
		{"#12", here, "o/here#12", ""},
		{"O/App#7", nil, "O/App#7", ""}, // with a repo, nobody is asked
		{"#12", nowhere, "", "can't tell which repo #12 is in here; use owner/repo#12"},
		{"", here, "", wrong("")},
		{"#", here, "", wrong("#")},
		{"x", here, "", wrong("x")},
		{"012", here, "", wrong("012")},
		{"0", here, "", wrong("0")},
		{"+5", here, "", wrong("+5")},
		{"-5", here, "", wrong("-5")},
		{"99999999999999999999", here, "", wrong("99999999999999999999")},
		{"o/app#1#2", here, "", wrong("o/app#1#2")},
		{"app#1", here, "", wrong("app#1")},
		{"1", func() (string, error) { return "odd", nil }, "", wrong("1")},
	}
	for _, tt := range tests {
		got, err := Parse(tt.text, tt.current)
		if tt.err != "" {
			if err == nil || err.Error() != tt.err {
				t.Errorf("Parse(%q) = %v, want the error %q", tt.text, err, tt.err)
			}
		} else if err != nil || got.String() != tt.want {
			t.Errorf("Parse(%q) = %v, %v; want %s", tt.text, got, err, tt.want)
		}
	}
}

func TestReviewID(t *testing.T) {
	for _, tt := range []struct {
		repo string
		n, k int
		want string
	}{
		{"o/app", 12, 1, "hopper-app-12"}, {"o/My.App_2", 12, 3, "hopper-my-app-2-12-3"}, {"o/...", 1, 1, "hopper-repo-1"},
		{"o/" + strings.Repeat("a", 53) + "-b", 12, 1, "hopper-" + strings.Repeat("a", 53) + "-12"},
	} {
		if got := ReviewID(tt.repo, tt.n, tt.k); got != tt.want || len(got) > 64 {
			t.Errorf("ReviewID(%s, %d, %d) = %s, want %s", tt.repo, tt.n, tt.k, got, tt.want)
		}
	}
}
