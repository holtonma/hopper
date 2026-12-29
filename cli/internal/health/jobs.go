package health

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/machine"
)

// agentNames are the programs that are agent sessions: what they start are the jobs.
var agentNames = []string{"claude", "codex", "gemini", "agy", "opencode"}

// runtimes run an agent's script, which is then their first argument that isn't one of their own flags.
func runtime(name string) bool {
	return name == "node" || name == "bun" || name == "deno" || strings.HasPrefix(name, "python")
}

// isAgent says whether a process is an agent session: by its name, its program, or the script its runtime runs.
// Node-hosted agents have node as their name.
func isAgent(p machine.Proc, more []string) bool {
	names := []string{p.Comm}
	if len(p.Args) > 0 {
		first := path.Base(p.Args[0])
		names = append(names, first)
		if runtime(first) {
			for _, arg := range p.Args[1:] {
				if !strings.HasPrefix(arg, "-") {
					names = append(names, path.Base(arg))
					break
				}
			}
		}
	}
	for _, name := range names {
		if slices.Contains(agentNames, name) || slices.Contains(more, name) {
			return true
		}
	}
	return false
}

// job is a process that an agent session started, with the processes it started in turn, but for agents and
// theirs: so jobs don't overlap.
type job struct {
	root    machine.Proc
	members []machine.Proc
}

// group finds the jobs, and the processes outside every job.
func group(procs []machine.Proc, agents []string) (jobs []job, outside []machine.Proc) {
	agent := map[int]bool{}
	children := map[int][]machine.Proc{}
	for _, p := range procs {
		agent[p.Pid] = isAgent(p, agents)
		children[p.Parent] = append(children[p.Parent], p)
	}
	in := map[int]bool{}
	for _, p := range procs {
		if !agent[p.Parent] || agent[p.Pid] || p.Parent == p.Pid {
			continue
		}
		j := job{root: p}
		for todo := []machine.Proc{p}; len(todo) > 0; {
			next := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if in[next.Pid] {
				continue
			}
			in[next.Pid] = true
			j.members = append(j.members, next)
			for _, child := range children[next.Pid] {
				if !agent[child.Pid] {
					todo = append(todo, child)
				}
			}
		}
		jobs = append(jobs, j)
	}
	for _, p := range procs {
		if !in[p.Pid] {
			outside = append(outside, p)
		}
	}
	return jobs, outside
}

// Snapshot is what the processes had used at one check, to tell what they used until the next.
type Snapshot struct {
	At     int64             `json:"at"`
	Uptime float64           `json:"uptime"`
	Ticks  map[string]uint64 `json:"ticks"` // a process's own CPU ticks, by its key
	Trees  map[string]uint64 `json:"trees"` // a job's CPU ticks with its ended children's, by its root's key
	IO     map[string]uint64 `json:"io"`    // a process's bytes read and written, by its key
}

func snapshot(at int64, uptime float64, procs []machine.Proc, jobs []job) *Snapshot {
	s := &Snapshot{At: at, Uptime: uptime, Ticks: map[string]uint64{}, Trees: map[string]uint64{}, IO: map[string]uint64{}}
	for _, p := range procs {
		s.Ticks[p.Key()] = p.Own
		if p.HasIO {
			s.IO[p.Key()] = p.IO
		}
	}
	for _, j := range jobs {
		s.Trees[j.root.Key()] = treeTicks(j)
	}
	return s
}

// treeTicks is what a job's processes used, and their children that ended: a child's ticks move into its parent's
// when it ends, so the sum doesn't jump then.
func treeTicks(j job) uint64 {
	var sum uint64
	for _, p := range j.members {
		sum += p.Own + p.Reaped
	}
	return sum
}

// maxGap is the longest time between two checks that still says what happened between them.
const maxGap = 180

// rates is what was used since the last snapshot, or nothing when there is none to compare with.
type rates struct {
	seconds int64
	last    *Snapshot
	uptime  float64
}

func since(last *Snapshot, now int64, uptime float64) (rates, bool) {
	if last == nil || now-last.At < 1 || now-last.At > maxGap || uptime < last.Uptime {
		return rates{}, false
	}
	return rates{seconds: now - last.At, last: last, uptime: uptime}, true
}

// isNew says whether a process started after the last snapshot, so all it used is since then.
func (r rates) isNew(p machine.Proc) bool {
	return float64(p.Start)/machine.TicksPerSecond > r.last.Uptime
}

func (r rates) delta(was map[string]uint64, p machine.Proc, now uint64) uint64 {
	before, ok := was[p.Key()]
	switch {
	case ok && now >= before:
		return now - before
	case !ok && r.isNew(p):
		return now
	}
	return 0
}

func (r rates) cpu(p machine.Proc) uint64 { return r.delta(r.last.Ticks, p, p.Own) }

func (r rates) io(p machine.Proc) uint64 {
	if !p.HasIO {
		return 0
	}
	return r.delta(r.last.IO, p, p.IO)
}

// jobCPU is what a job used, its ended children included.
func (r rates) jobCPU(j job) uint64 {
	now := treeTicks(j)
	before, ok := r.last.Trees[j.root.Key()]
	switch {
	case ok && now >= before:
		return now - before
	case !ok && r.isNew(j.root):
		return now
	}
	return 0
}

// busy says whether a job used at least a tenth of one CPU.
func (r rates) busy(j job) bool {
	return r.jobCPU(j)*10 >= uint64(r.seconds)*machine.TicksPerSecond
}

// Who is a job or a process that used the machine, and its share of what all used.
type Who struct {
	Lane    string  `json:"lane"`
	Pid     int     `json:"pid"`
	Command string  `json:"command"`
	Dir     string  `json:"dir"`
	Share   float64 `json:"share"`
}

// top is who used the most: of CPU, or of the disk with io. At most three, each with some use.
func (r rates) top(jobs []job, outside []machine.Proc, io bool) []Who {
	type use struct {
		who    Who
		amount uint64
	}
	var all []use
	var total uint64
	for _, j := range jobs {
		var amount uint64
		busiest, most := j.root, uint64(0)
		for _, p := range j.members {
			used := r.cpu(p)
			if io {
				used = r.io(p)
				amount += used
			}
			if used > most {
				busiest, most = p, used
			}
		}
		if !io {
			amount = r.jobCPU(j)
		}
		dir := busiest.Dir
		if dir == "" {
			dir = j.root.Dir
		}
		lane := cmp.Or(j.root.Lane, busiest.Lane)
		all = append(all, use{Who{Lane: lane, Pid: j.root.Pid, Command: busiest.Command, Dir: dir}, amount})
		total += amount
	}
	for _, p := range outside {
		amount := r.cpu(p)
		if io {
			amount = r.io(p)
		}
		all = append(all, use{Who{Lane: p.Lane, Pid: p.Pid, Command: p.Command, Dir: p.Dir}, amount})
		total += amount
	}
	slices.SortStableFunc(all, func(a, b use) int {
		return cmp.Or(cmp.Compare(b.amount, a.amount), cmp.Compare(a.who.Pid, b.who.Pid))
	})
	var top []Who
	for _, u := range all {
		if len(top) == 3 || u.amount == 0 {
			break
		}
		u.who.Share = float64(u.amount) * 100 / float64(total)
		top = append(top, u.who)
	}
	return top
}
