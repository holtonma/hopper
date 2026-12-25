package run

import (
	"strings"
	"testing"
	"time"
)

func env(values map[string]string) (Env, *strings.Builder) {
	var stderr strings.Builder
	return Env{Getenv: func(name string) string { return values[name] }, Stderr: &stderr}, &stderr
}

func TestFail(t *testing.T) {
	e, stderr := env(nil)
	if code := e.Fail(Usage, "no."); code != 2 || stderr.String() != "hopper: no.\n" {
		t.Errorf("Fail = %d, %q", code, stderr)
	}
}

func TestStateDir(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"its own variable", map[string]string{"XDG_STATE_HOME": "/s", "HOME": "/h"}, "/s/hopper"},
		{"under HOME", map[string]string{"HOME": "/h"}, "/h/.local/state/hopper"},
		{"as it is written", map[string]string{"XDG_STATE_HOME": "/link/.."}, "/link/../hopper"},
		{"neither", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, _ := env(tt.env)
			got, err := e.StateDir()
			if got != tt.want || (err == nil) != (tt.want != "") {
				t.Errorf("StateDir = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestRefreshFile(t *testing.T) {
	e, _ := env(map[string]string{"XDG_STATE_HOME": "/s"})
	if got := e.RefreshFile("block:a/../b-1.x_Z"); got != "/s/hopper/wake/block_a_.._b-1.x_Z.refresh" {
		t.Errorf("RefreshFile = %q", got)
	}
	e, _ = env(nil)
	if got := e.RefreshFile("block:a"); got != "" {
		t.Errorf("RefreshFile = %q without a state folder", got)
	}
}

func TestUnix(t *testing.T) {
	vars := map[string]string{}
	e, _ := env(vars)
	e.Clock.Now = func() time.Time { return time.Unix(5, 6) }
	if now, err := e.Unix(); err != nil || now != 5 {
		t.Errorf("the clock: %d, %v", now, err)
	}
	vars["HOPPER_NOW"] = "7"
	if now, err := e.Unix(); err != nil || now != 7 {
		t.Errorf("HOPPER_NOW: %d, %v", now, err)
	}
	vars["HOPPER_NOW"] = "soon"
	if now, err := e.Unix(); err == nil {
		t.Errorf("got %d and no error", now)
	}
}

func TestOneLine(t *testing.T) {
	for text, want := range map[string]string{
		"a\nb\r\tc":              "a b  c",
		strings.Repeat("é", 200): strings.Repeat("é", 200),
		strings.Repeat("é", 201): strings.Repeat("é", 199) + "…",
	} {
		if got := OneLine(text); got != want {
			t.Errorf("OneLine(%q) = %q", text, got)
		}
	}
}

func TestBasics(t *testing.T) {
	for have, want := range map[string]string{
		"jq gh": "",
		"gh":    "jq is needed (brew install jq, or apt install jq).",
		"jq":    "gh is needed (https://cli.github.com).",
		"":      "jq is needed (brew install jq, or apt install jq).",
	} {
		find := func(tool string) bool { return strings.Contains(" "+have+" ", " "+tool+" ") }
		if got := Basics(find); got != want {
			t.Errorf("with %q: %q, want %q", have, got, want)
		}
	}
}
