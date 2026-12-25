package slots

import (
	"testing"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

func TestTook(t *testing.T) {
	for seconds, want := range map[int64]string{0: "0s", 59: "59s", 60: "1m", 3599: "59m", 3600: "1h00m", 7500: "2h05m"} {
		if got := Took(seconds); got != want {
			t.Errorf("%d: got %q", seconds, got)
		}
	}
}

func TestTookIsNeverNegative(t *testing.T) {
	if got := Took(-12); got != "0s" {
		t.Errorf("Took(-12) = %s", got)
	}
}

func TestShow(t *testing.T) {
	s := Status{Limit: 2, Now: 3700, Slots: []State{
		{N: 1, Holder: &Record{Pid: 7, Who: "lane-2", Command: "make test", Dir: "/w", Since: 1000}},
		{N: 2},
		{N: 3, Free: false},
		{N: 4, Free: true},
	}, Waiting: []Record{{Pid: 9, Command: "cargo test", Dir: "/x", Since: 3690, Train: true, Who: "train o/app 1"}}}
	s.Slots[1].Free = false
	s.Slots[1].Holder = &Record{Pid: 8, Since: 4000} // a clock that stepped back shows 0s
	want := `Build slots: 3 of 2 in use, 1 waiting.
  slot 1  lane-2  45m  make test  (/w)
  slot 2  pid 8  0s    ()
  slot 3  held
  slot 4  free
Waiting:
  1. train o/app 1  10s  cargo test  (/x)
`
	if got := s.Text(); got != want {
		t.Errorf("Text:\n%s\nwant\n%s", got, want)
	}
	got := jsontext.Compact(s.JSON())
	wantJSON := `{"limit":2,"in_use":3,"slots":[` +
		`{"slot":1,"free":false,"pid":7,"who":"lane-2","train":false,"command":"make test","dir":"/w","since":1000,"seconds":2700},` +
		`{"slot":2,"free":false,"pid":8,"who":"","train":false,"command":"","dir":"","since":4000,"seconds":0},` +
		`{"slot":3,"free":false},{"slot":4,"free":true}],` +
		`"waiting":[{"place":1,"pid":9,"who":"train o/app 1","train":true,"command":"cargo test","dir":"/x","since":3690,"seconds":10}]}`
	if got != wantJSON {
		t.Errorf("JSON:\n%s\nwant\n%s", got, wantJSON)
	}
	empty := Status{Limit: 1, Slots: []State{{N: 1, Free: true}}}
	if got := jsontext.Compact(empty.JSON()); got != `{"limit":1,"in_use":0,"slots":[{"slot":1,"free":true}],"waiting":[]}` {
		t.Errorf("empty JSON: %s", got)
	}
}
