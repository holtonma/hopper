package train

import (
	"strings"
	"testing"
	"time"

	"github.com/holtonma/hopper/cli/internal/run"
	"github.com/holtonma/hopper/cli/internal/slots"
	"github.com/holtonma/hopper/cli/internal/trainstate"
)

// The train's tests run in one of the machine's build slots, held as the train's, and a hopper slot run in them
// runs in that slot.
func TestTheTestsRunInABuildSlot(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write("tools/probe", "#!/bin/sh\ncp "+b.dir+"/state/hopper/slots/slot.$HOPPER_BUILD_SLOT "+b.dir+"/holder.out\n")
	b.write("settings", strings.Replace(b.read("settings"), `"tests": [["true"]]`,
		`"tests": [["probe"]], "env": {"path_prepend": ["~/tools"]}`, 1))
	b.assemble(run.OK)
	holder := trainstate.ReadObject(b.dir + "/holder.out")
	if holder == nil || holder.Get("train") != true || holder.Get("who") != "train o/app 20270106-1" ||
		holder.Get("command") != "the train's tests" {
		t.Errorf("the slot's holder was %v", holder)
	}
	if s, err := slots.Read(b.assembleEnv()); err != nil || s.InUse() != 0 {
		t.Errorf("after the train: %+v, %v", s, err)
	}
}

// With every slot held, the train waits at the front of the line, and goes once one is free.
func TestTheTrainWaitsForABuildSlot(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write(".config/hopper/config", b.read(".config/hopper/config")+"slots=1\n")
	env := b.assembleEnv()
	held, err := slots.Take(t.Context(), env, slots.Request{Who: "lane-1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(time.Minute)
		for time.Now().Before(deadline) {
			if s, err := slots.Read(env); err == nil && len(s.Waiting) == 1 && s.Waiting[0].Train {
				released <- held.Release()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		released <- held.Release()
	}()
	b.assemble(run.OK)
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.stderr.String(), "hopper: waiting for a build slot: 1 of 1 in use; the train goes first") {
		t.Errorf("stderr: %s", &b.stderr)
	}
}

// A slots= that isn't a number stops the train before its tests, with what to fix.
func TestABadSlotsSettingStopsTheTrain(t *testing.T) {
	b := newAssemble(t)
	b.car(301, "a.txt", "a\n")
	b.write(".config/hopper/config", b.read(".config/hopper/config")+"slots=lots\n")
	b.assemble(run.Error)
	if !strings.Contains(b.stderr.String(), "slots=lots in "+b.dir+"/.config/hopper/config must be a whole number from 1 to 64; fix it there; then run hopper train assemble again.") {
		t.Errorf("stderr: %s", &b.stderr)
	}
}
