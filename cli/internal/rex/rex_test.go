package rex

import "testing"

func TestDetect(t *testing.T) {
	env := map[string]string{"REX_BLOCK": "block:1"}
	if p := Detect(func(k string) string { return env[k] }); !p.InRex || p.Block != "block:1" || p.Words() != "in a Rex pane" {
		t.Errorf("in Rex: %+v", p)
	}
	if p := Detect(func(string) string { return "" }); p.InRex || p.Words() != "in a terminal" {
		t.Errorf("elsewhere: %+v", p)
	}
	if len(Reserved) != 0 {
		t.Errorf("Reserved = %v: Rex documents no block keys yet", Reserved)
	}
}
