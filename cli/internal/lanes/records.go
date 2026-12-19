package lanes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/lock"
	"github.com/holtonma/hopper/cli/internal/run"
)

// One file per claimed item, <state>/hopper/lanes/<owner>/<repo>/<number>.json: {lane, ref,
// claimed_at, block}. block is the Rex pane that claimed it for itself, or null. Written by a claim,
// removed when the item leaves In progress. For hopper map, and block for hopper desk brief.

// recordsLimit is how long a record waits for the lock of its folder: 45 polls in the shell.
const recordsLimit = 9 * time.Second

// Records are the lane records of this machine.
type Records struct{ env run.Env }

// NewRecords returns the records for env.
func NewRecords(env run.Env) Records { return Records{env} }

// folder is the folder of a repo's records, and the file of a ref's record ("owner/repo#12").
func (r Records) file(ref string) (folder, file string, err error) {
	state, err := r.env.StateDir()
	if err != nil {
		return "", "", err
	}
	repo, number, _ := strings.Cut(ref, "#")
	folder = filepath.Join(state, "lanes", jsontext.Lower(repo))
	return folder, filepath.Join(folder, number+".json"), nil
}

// Set records that lane ("" for none) has ref, in place of what that lane had in the same repo. Call
// it with the lane lock held. It never fails its caller: a problem is a note on stderr.
func (r Records) Set(ctx context.Context, ref, lane string) {
	folder, own, err := r.file(ref)
	cant := func() { r.env.Note(fmt.Sprintf("couldn't record which lane has %s in %s.", ref, folder)) }
	if err != nil {
		cant()
		return
	}
	// A claim for another lane (--lane) says nothing about this pane.
	var block any
	if pane := r.env.Getenv("REX_BLOCK"); lane == Name("", r.env.Getenv) && ValidName(pane) {
		block = pane
	}
	var record jsontext.Object
	record.Set("lane", orNull(lane))
	record.Set("ref", ref)
	record.Set("claimed_at", r.env.Clock.Now().UTC().Format("2006-01-02T15:04:05Z"))
	record.Set("block", block)
	if err := os.MkdirAll(folder, 0o777); err != nil {
		cant()
		return
	}
	held, err := lock.Take(ctx, r.env.Clock, filepath.Join(folder, ".lock"), recordsLimit)
	if err != nil {
		cant()
		return
	}
	defer func() { _ = held.Drop() }()
	if err := files.Publish(own, jsontext.Compact(&record)+"\n"); err != nil {
		cant()
		return
	}
	if lane == "" {
		return
	}
	others, _ := os.ReadDir(folder) // not Glob: the folder's own name can have a [ in it
	for _, entry := range others {
		other := filepath.Join(folder, entry.Name())
		if strings.HasSuffix(other, ".json") && other != own && laneOf(other) == lane {
			_ = os.Remove(other)
		}
	}
}

func orNull(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// laneOf is the lane a record file names, as jq's .lane // empty: "" when there is none.
func laneOf(file string) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var record struct{ Lane any }
	if json.Unmarshal(text, &record) != nil {
		return ""
	}
	name, _ := record.Lane.(string)
	return name
}

// Lane returns the lane that ref's record names; "" without a record, or when it is damaged or has no
// name. The board says whether the claim still holds.
func (r Records) Lane(ref string) string {
	_, file, err := r.file(ref)
	if err != nil {
		return ""
	}
	if name := laneOf(file); ValidName(name) {
		return name
	}
	return ""
}

// claimedRef is the ref that a record must have to count.
var claimedRef = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+#[1-9][0-9]*$`)

// Record is which lane has an item.
type Record struct {
	Repo, Ref, ClaimedAt string
	Lane                 *string // nil for a claim without a lane's name
	Block                *string // the Rex pane that has it, when it is known
}

// All returns the records of every repo, the oldest claim first. A damaged one, or one removed while this
// reads, is left out. A record can outlive its claim: only the board says whether it still holds.
func (r Records) All() ([]Record, error) {
	state, err := r.env.StateDir()
	if err != nil {
		return nil, err
	}
	var all []Record
	for _, owner := range shown(state + "/lanes") {
		for _, repo := range shown(owner) {
			for _, file := range shown(repo) {
				if !strings.HasSuffix(file, ".json") {
					continue
				}
				if text, err := os.ReadFile(file); err == nil {
					all = append(all, records(text)...)
				}
			}
		}
	}
	slices.SortStableFunc(all, func(a, b Record) int { return strings.Compare(a.ClaimedAt, b.ClaimedAt) })
	return all, nil
}

// shown returns the paths in a folder that a shell's * gives.
func shown(dir string) []string {
	entries, _ := os.ReadDir(dir) // none when nothing was ever claimed, or when this is a file
	var paths []string
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".") {
			paths = append(paths, dir+"/"+entry.Name())
		}
	}
	return paths
}

// records returns the good records in a file, up to what can't be read.
func records(text []byte) []Record {
	var found []Record
	for values := jsontext.NewDecoder(text); ; {
		v, err := values.Next()
		if err != nil {
			return found
		}
		o, ok := v.(*jsontext.Object)
		if !ok {
			continue
		}
		ref, _ := o.Get("ref").(string)
		at, dated := o.Get("claimed_at").(string)
		lane, named := o.Get("lane").(string)
		if !claimedRef.MatchString(ref) || !dated || !named && o.Get("lane") != nil {
			continue
		}
		one := Record{Ref: ref, ClaimedAt: at}
		one.Repo, _, _ = strings.Cut(ref, "#")
		if named {
			one.Lane = &lane
		}
		if block, ok := o.Get("block").(string); ok {
			one.Block = &block
		} else if strings.HasPrefix(lane, "block:") { // an older hopper wrote no block, but a lane's name can be one
			one.Block = &lane
		}
		found = append(found, one)
	}
}

// Has says whether ref has a record, with a name in it or not.
func (r Records) Has(ref string) bool {
	_, file, err := r.file(ref)
	if err != nil {
		return false
	}
	_, err = os.Lstat(file)
	return err == nil
}

// Clear removes ref's record: no lane has it any more. Call it with the lane lock held, since before
// the Status was written: else the record can be that of a lane that has claimed ref in between.
func (r Records) Clear(ref string) {
	_, file, err := r.file(ref)
	if err != nil {
		return
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.env.Note(fmt.Sprintf("couldn't remove the lane record %s; remove it by hand.", file))
	}
}
