package wake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
)

// What the cksum command says.
func TestSum(t *testing.T) {
	for text, want := range map[string]string{
		"hello": "3287646509-5", "": "4294967295-0", "hello\n\n": "3287646509-5", strings.Repeat("a", 70000): "3508083167-70000",
	} {
		if got := sum(text); got != want {
			t.Errorf("sum of %d bytes = %s, want %s", len(text), got, want)
		}
	}
}

func TestReadScreen(t *testing.T) {
	const rule = "──────"
	empty := "\n" + rule + "\n❯\u00a0\n" + rule
	for _, tt := range []struct {
		name, in string
		want     screen
	}{
		{"nothing", "", screen{}},
		{
			"a banner", "a\n\n  ⎿\u00a0 " + limit + "  " + empty + "\n\n",
			screen{prompt: true, above: "a\n\n  ⎿  " + limit, line: limit, near: "  ⎿  " + limit},
		},
		{"a box", "⏺ hi\n╭────╮\n│ >  │\n╰────╯\n  ? for shortcuts", screen{prompt: true, above: "⏺ hi", line: "hi"}},
		{
			"hints", "● one\n  ⎿ /upgrade now\n✻ Worked for 3m 2s" + empty,
			screen{prompt: true, above: "● one\n  ⎿ /upgrade now\n✻ Worked for 3m 2s", line: "one"},
		},
		{"hints only", "/upgrade" + empty, screen{prompt: true, above: "/upgrade"}},
		{"a draft", "usage limit\n" + rule + "\n❯ hi\n" + rule, screen{line: "usage limit", near: "usage limit"}},
		{"a box without spaces", "usage limit\n────\n│❯│\n────", screen{prompt: true, above: "usage limit", line: "usage limit", near: "usage limit"}},
		{"an odd space in the box", "a\n────\n\u2003❯\u2003\u2003│\n────", screen{prompt: true, above: "a", line: "a"}},
		{"a draft after an odd space", "a\n────\n❯\u2003hi\n────", screen{line: "a"}},
		{"a menu", "a" + empty + "\n❯ 1. Stop", screen{line: "a"}},
		{"a long footer", "a" + empty + strings.Repeat("\nx", 9), screen{line: "a"}},
		{
			"going on by itself", "Continuing automatically at 3" + empty,
			screen{prompt: true, auto: true, above: "Continuing automatically at 3", line: "Continuing automatically at 3"},
		},
		{"working", "a" + empty + "\n  ESC to interrupt", screen{prompt: true, auto: true, interrupt: true, above: "a", line: "a"}},
		{"working, with a draft", rule + "\n❯ hi\n" + rule + "\nesc to interrupt", screen{interrupt: true}},
		{"far up it proves nothing", "esc to interrupt" + strings.Repeat("\nx", 10), screen{line: "x"}},
		{
			"60 lines, and 40 above the box", "usage limit" + strings.Repeat("\nx", 80) + empty,
			screen{prompt: true, above: strings.Repeat("x\n", 39) + "x", line: "x"},
		},
		{"odd bytes", "nul \x00here \xff" + empty, screen{prompt: true, above: "nul here \ufffd", line: "nul here \ufffd"}},
	} {
		if got := readScreen(tt.in); got != tt.want {
			t.Errorf("%s:\n got %+v\nwant %+v", tt.name, got, tt.want)
		}
	}
}

func TestBanners(t *testing.T) {
	own, err := newBanners(defaultPattern)
	if err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]bool{
		limit: true,
		"you HAVE hit your weekly limit. RESETS at 3:30 PM.": true,
		"You’ve hit your limit · resets Nov 20, 11pm":        true,
		"Usage limit reached. Try again later.":              true,
		"5-hour limit reached":                               true,
		"You've hit your limit":                              false,
		limit + ", so I stopped":                             false,
		`"` + limit + `"`:                                    false,
		"":                                                   false,
	} {
		if got := own.match(line); got != want {
			t.Errorf("match(%q) = %t", line, got)
		}
	}
}

func TestTheConfigsPattern(t *testing.T) {
	b := newBox(t)
	const file = ".config/hopper/config"
	b.write(file, "wake_pattern=cap (hit|gone)\n")
	banners := configured(b.env())
	if !banners.match("Cap gone.") || !banners.match("cap hit; resets 3pm") || banners.match(limit) {
		t.Error("the pattern in the config must count, and alone")
	}
	b.write(file, "wake_pattern=\n")
	if !configured(b.env()).match(limit) {
		t.Error("an empty pattern is none")
	}
	for _, pattern := range []string{"cap (", "a)(b", `(a)\1`, `\Qcap`} {
		b.write(file, "wake_pattern="+pattern+"\n")
		if configured(b.env()).match(limit) || !strings.Contains(b.stderr.String(), "can't read wake_pattern in "+b.home+"/"+file) {
			t.Errorf("%s: %s", pattern, &b.stderr)
		}
	}
	b.remove(file)
	b.write(file+"/x", "")
	if !configured(b.env()).match(limit) || !strings.Contains(b.stderr.String(), "Using hopper's own wake_pattern") {
		t.Errorf("a config that can't be read: %s", &b.stderr)
	}
}

func TestResetTime(t *testing.T) {
	newYork := zoneNamed("America/New_York")
	at := func(text string) int64 {
		t.Helper()
		when, err := time.ParseInLocation("2006-01-02 15:04", text, newYork)
		if err != nil {
			t.Fatal(err)
		}
		return when.Unix()
	}
	const unreadable = ""
	for _, tt := range []struct{ text, seen, want string }{
		{"resets 3pm", "2026-12-11 14:00", "2026-12-11 15:00"},
		{"Resets at 3:30 PM", "2026-12-11 14:00", "2026-12-11 15:30"},
		{"resets 15:00", "2026-12-11 14:00", "2026-12-11 15:00"},
		{"resets 12am", "2026-12-11 14:00", "2026-12-12 00:00"},
		{"resets 12pm", "2026-12-11 14:00", "2026-12-12 12:00"},
		{"resets 2pm", "2026-12-11 14:01", "2026-12-11 14:00"}, // within the minute
		{"resets 2pm", "2026-12-11 14:02", "2026-12-12 14:00"},
		{"resets 1pm, resets 4pm", "2026-12-11 14:00", "2026-12-11 16:00"},
		{"resets 1:40pm (America/Chicago)", "2026-12-11 14:00", "2026-12-11 14:40"},
		{"resets 8pm (UTC)", "2026-12-11 14:00", "2026-12-11 15:00"},
		{"resets 8pm (Nowhere/City)", "2026-12-11 14:00", "2026-12-11 15:00"}, // UTC, as with date
		{"resets Dec 20 at 11pm", "2026-12-11 14:00", "2026-12-20 23:00"},
		{"resets January 2, 9am", "2026-12-11 14:00", "2027-01-02 09:00"},
		{"resets Dec 30 at 9am", "2027-01-05 14:00", "2026-12-30 09:00"},
		{"resets 25:00", "2026-12-11 14:00", unreadable},
		{"resets 3:75pm", "2026-12-11 14:00", unreadable},
		{"resets Feb 30 at 9am", "2026-12-11 14:00", unreadable},
		{"resets soon", "2026-12-11 14:00", unreadable},
		// The clocks go from 2:00 to 3:00, so there is no 2:30.
		{"resets 2:30am", "2026-03-08 00:30", unreadable},
		{"resets 3am", "2026-03-08 00:30", "2026-03-08 03:00"},
	} {
		got, ok := resetTime(tt.text, at(tt.seen), newYork)
		if ok != (tt.want != unreadable) || ok && got != at(tt.want) {
			t.Errorf("%q seen %s: %s, %t; want %q", tt.text, tt.seen, time.Unix(got, 0).In(newYork), ok, tt.want)
		}
	}
	// On the day with two of them, the first 1:30, as with date.
	if got, _ := resetTime("resets 1:30am", at("2026-11-01 00:30"), newYork); got != 1793511000 {
		t.Errorf("1:30 on the day with two is %d", got)
	}
}

func TestLocalZone(t *testing.T) {
	offset := func(env run.Env) int {
		_, seconds := time.Unix(t1400, 0).In(localZone(env)).Zone()
		return seconds
	}
	const tokyo = "/usr/share/zoneinfo/Asia/Tokyo"
	b := newBox(t)
	for tz, want := range map[string]int{
		"Asia/Kolkata": 19800, ":Europe/Berlin": 3600, "EST5EDT": -18000, "UTC": 0, "Nowhere/City": 0,
		tokyo: 32400, ":" + tokyo: 32400, "/none": 0, b.home + "/system": 0,
	} {
		t.Setenv("TZ", tz)
		if got := offset(b.env()); got != want {
			t.Errorf("TZ=%s is %d seconds from UTC, want %d", tz, got, want)
		}
	}
	t.Setenv("TZ", "")
	before := localtime
	t.Cleanup(func() { localtime = before })
	for link, want := range map[string]int{"/var/db/timezone/zoneinfo/Asia/Tokyo": 32400, "/etc/other": 0, "": 0} {
		localtime = filepath.Join(t.TempDir(), "localtime")
		if link != "" {
			if err := os.Symlink(link, localtime); err != nil {
				t.Fatal(err)
			}
		}
		if got := offset(b.env()); got != want {
			t.Errorf("a link to %q is %d seconds from UTC, want %d", link, got, want)
		}
	}
}
