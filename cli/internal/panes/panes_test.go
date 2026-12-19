package panes

import (
	"os"
	"testing"
)

// A rex whose panes are files: pane-ID has the program status, or is missing for a pane that is gone.
const manyPanes = `#!/bin/sh
cmd=$1
while [ "$1" != -b ]; do shift; done
file="$HOME/pane-$2"
[ -e "$file" ] || { echo "Error: block target \"$2\" not found" >&2; exit 3; }
status=$(cat "$file")
echo "$cmd" >>"$file.asked"
case "$status" in
  broken) echo "Error: connection refused" >&2; exit 1 ;;
  hung) exec sleep 300 ;;
esac
if [ "$cmd" = capture ]; then cat "$file.screen" 2>/dev/null; exit 0; fi
[ -z "$status" ] || echo "{\"records\":[{\"id\":\"x\",\"state\":\"other\"},{\"state\":\"$status\"}]}"
`

func TestPanes(t *testing.T) {
	b := newBox(t)
	b.write("bin/rex", manyPanes)
	for _, status := range []string{"working", "idle", "done", "error", "failed", "blocked", "waiting", "broken", "hung"} {
		b.write("pane-"+status, status)
	}
	const box = "\n────\n❯ \n────\n"
	for name, screen := range map[string]string{
		"busy": "a" + box + "  esc to interrupt", "free": "a" + box, "draft": "a\n────\n❯ hi\n────\n  esc to interrupt", "blank": "",
	} {
		b.write("pane-"+name, "")
		b.write("pane-"+name+".screen", screen)
	}
	b.states("working\nidle\ndone\nerror\nfailed\nblocked\nwaiting\n\nbroken\nhung\nnone\nbusy\nfree\ndraft\nidle\nblank",
		`{"working":"working","idle":"idle","done":"idle","error":"idle","failed":"idle","blocked":"waiting","waiting":"waiting",`+
			`"broken":"unknown","hung":"unknown","none":"gone","busy":"working","free":"idle","draft":"unknown","blank":"unknown"}`)
	if asked := b.read("pane-idle.asked"); asked != "capture\nblock\n" {
		t.Errorf("a block named twice was asked %q", asked)
	}
	b.states("", "{}")
	if err := os.Remove("bin/rex"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", b.home+"/bin")
	b.states("idle\n", "null")
}
