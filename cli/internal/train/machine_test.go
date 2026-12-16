package train

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/holtonma/hopper/cli/internal/run"
)

func TestAwakeProblem(t *testing.T) {
	b := newBox(t)
	const closed = `"AppleClamshellState" = Yes\n"AppleClamshellCausesSleep" = Yes`
	for _, tt := range []struct{ system, power, lid, want string }{
		{"Linux", "'Battery Power'", closed, ""},
		{"Darwin", "Now drawing from 'AC Power'", `"AppleClamshellState" = Yes\n"AppleClamshellCausesSleep" = No`, ""},
		{"Darwin", "Now drawing from 'Battery Power'", "", "this Mac is on battery power and could sleep while the train is out; plug it in"},
		{"Darwin", "Now drawing from 'UPS Power'", "", "this Mac is on battery power and could sleep while the train is out; plug it in"},
		{"Darwin", "Now drawing from 'AC Power'", closed, "this Mac's lid is closed and it could sleep while the train is out; open it"},
	} {
		b.write("bin/uname", "#!/bin/sh\necho "+tt.system+"\n")
		b.write("bin/pmset", "#!/bin/sh\ncat power\n")
		b.write("power", tt.power)
		b.write("bin/ioreg", "#!/bin/sh\ncat lid\n")
		b.write("lid", strings.ReplaceAll(tt.lid, `\n`, "\n"))
		if got := awakeProblem(t.Context()); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
	b.write("bin/pmset", "#!/bin/sh\ncat power\nexit 1\n") // no answer is no problem
	b.write("bin/ioreg", "#!/bin/sh\ncat lid\nexit 1\n")
	b.write("power", "'Battery Power'")
	if got := awakeProblem(t.Context()); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestSessionMark(t *testing.T) {
	one := sessionMark([]string{"PWD=/a", "B=2", "A=1", "SHLVL=3", "_=/bin/x", "OLDPWD=/z", "HOPPER_HOME=/h", "PROJECT={}"})
	if two := sessionMark([]string{"A=1", "B=2", "SHLVL=1", "PROJECT=mine"}); one != two {
		t.Errorf("one session has the marks %s and %s", one, two)
	}
	if other := sessionMark([]string{"A=1", "B=3"}); one == other {
		t.Error("two sessions have one mark")
	}
	for _, text := range []string{"", "a", "A=1\nB=2\n", strings.Repeat("long ", 1000)} {
		cmd := exec.CommandContext(t.Context(), "cksum")
		cmd.Stdin = strings.NewReader(text)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if got, want := strconv.FormatUint(uint64(cksum([]byte(text))), 10), strings.Fields(string(out))[0]; got != want {
			t.Errorf("cksum of %d bytes is %s, want %s", len(text), got, want)
		}
	}
	b := newBox(t)
	if code := RunSessionMark(t.Context(), nil, b.env()); code != run.OK || len(b.stdout.String()) < 2 {
		t.Errorf("train-session-mark = %d, %q", code, &b.stdout)
	}
}
