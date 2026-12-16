package run

import (
	"strings"
	"testing"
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
