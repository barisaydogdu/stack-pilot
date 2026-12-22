package monitoring

import (
	"cmp"
	"errors"
	"os"
	"slices"
	"syscall"
	"time"

	"stackpilot/internal/process"
	"stackpilot/internal/procfs"
)

// Member is one process of a managed service. Arguments are left out because
// they can contain credentials.
type Member struct {
	PID     int      `json:"pid"`
	Parent  int      `json:"parent_pid"`
	Name    string   `json:"name"`
	CPU     *float64 `json:"cpu_percent"`
	Memory  uint64   `json:"memory_bytes"`
	Threads int      `json:"thread_count"`
	Uptime  int64    `json:"uptime_seconds"`
	Leader  bool     `json:"leader"`
	// Detached marks a descendant that left the managed session. Stopping
	// the service does not reach it.
	Detached bool `json:"detached"`
}

// measure is immutable after publication.
type measure struct {
	Usage
	execution string
	at        time.Time
	pending   bool   // the first sample has no rates yet
	problem   string // why nothing could be measured
	members   []Member
}

type counter struct {
	cpu uint64
	io  *procfs.IO
}

type groupState struct {
	seen map[procfs.Identity]counter
	// Totals keep growing when a measured child exits.
	read, written uint64
	pss           *uint64
	pssAge        int
}

// natives turns process scans into service usage. Only the native sampling
// loop uses it.
type natives struct {
	fs     procfs.FS
	states map[string]*groupState // by execution
	last   time.Time
	uptime time.Duration
}

func gone(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// members assigns every process to at most one service. Sessions are certain,
// because the kernel keeps the leader's PID reserved while its session lives.
// Descendants that started their own session are added through their parents.
func members(list []procfs.Process, live []process.Live) map[string][]procfs.Process {
	owner := owners(list, live)
	result := map[string][]procfs.Process{}
	for _, p := range list {
		if l, ok := owner[p.PID]; ok && !p.Dead() {
			result[l.Execution] = append(result[l.Execution], p)
		}
	}
	return result
}

// Assign maps process IDs to the managed service that they belong to.
func Assign(list []procfs.Process, live []process.Live) map[int]string {
	result := map[int]string{}
	for pid, l := range owners(list, live) {
		result[pid] = l.Service
	}
	return result
}

func owners(list []procfs.Process, live []process.Live) map[int]process.Live {
	byPID, children := map[int]procfs.Process{}, map[int][]int{}
	for _, p := range list {
		byPID[p.PID] = p
		children[p.Parent] = append(children[p.Parent], p.PID)
	}
	owner := map[int]process.Live{}
	leaders := map[int]process.Live{}
	for _, l := range live {
		if p, ok := byPID[l.PID]; ok && p.Start == l.Start && p.Session == l.PID {
			leaders[l.PID] = l
		}
	}
	for _, p := range list {
		if l, ok := leaders[p.Session]; ok {
			owner[p.PID] = l
		}
	}
	queue := []int{}
	for pid := range owner {
		queue = append(queue, pid)
	}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, child := range children[pid] {
			if _, taken := owner[child]; !taken {
				owner[child] = owner[pid]
				queue = append(queue, child)
			}
		}
	}
	return owner
}

// sample measures all live groups with a single scan.
func (n *natives) sample(live []process.Live, cores int, now time.Time) map[string]*measure {
	result := map[string]*measure{}
	if len(live) == 0 {
		n.states, n.last = map[string]*groupState{}, time.Time{}
		return result
	}
	uptime, err := n.fs.Uptime()
	list, scanned := n.fs.Scan()
	if err != nil || scanned != nil {
		for _, l := range live {
			result[l.Service] = &measure{execution: l.Execution, at: now, problem: "Process information is not readable"}
		}
		return result
	}
	groups := members(list, live)
	elapsed := now.Sub(n.last)
	previous := uint64(n.uptime * procfs.Ticks / time.Second)
	states := map[string]*groupState{}
	for _, l := range live {
		m := &measure{execution: l.Execution, at: now}
		result[l.Service] = m
		group := groups[l.Execution]
		if len(group) == 0 {
			m.problem = "The process identity could not be verified"
			continue
		}
		old := n.states[l.Execution]
		first := old == nil
		if first {
			old = &groupState{seen: map[procfs.Identity]counter{}}
		}
		state := &groupState{seen: map[procfs.Identity]counter{}, read: old.read, written: old.written, pss: old.pss, pssAge: old.pssAge + 1}
		states[l.Execution] = state
		n.measure(m, l, group, old, state, first, elapsed, previous, uptime)
		m.HostCPU = scale(m.CPU, float64(cores))
	}
	n.states, n.last, n.uptime = states, now, uptime
	return result
}

const pssEvery = 5 // samples between two PSS readings

func (n *natives) measure(m *measure, l process.Live, group []procfs.Process, old, state *groupState, first bool, elapsed time.Duration, previous uint64, uptime time.Duration) {
	var ticks, resident, virtual, read, written uint64
	threads, files := 0, 0
	readable, storage, open := true, true, true
	for _, p := range group {
		c := counter{cpu: p.CPU}
		before, known := old.seen[p.Identity()]
		// A process that began after the previous scan used all of its CPU
		// time within this interval.
		if !known && p.Start < previous && !first {
			before, known = counter{cpu: p.CPU}, true
		}
		member := Member{PID: p.PID, Parent: p.Parent, Name: n.fs.Title(p), Memory: p.Resident, Threads: p.Threads, Uptime: int64(p.Age(uptime) / time.Second), Leader: p.PID == l.PID, Detached: p.Session != l.PID}
		if !first && p.CPU >= before.cpu {
			used := p.CPU - before.cpu
			ticks += used
			member.CPU = percent(time.Duration(used)*time.Second/procfs.Ticks, elapsed)
		}
		resident += p.Resident
		virtual += p.Virtual
		threads += p.Threads
		if value, err := n.fs.IO(p.PID); err == nil {
			c.io = &value
			base := procfs.IO{}
			if before.io != nil {
				base = *before.io
			} else if known {
				base = value // Without an earlier reading there is no interval.
			}
			if value.Read >= base.Read && value.Written >= base.Written {
				read, written = read+value.Read-base.Read, written+value.Written-base.Written
			}
		} else if !gone(err) {
			storage = false
		}
		if count, err := n.fs.Descriptors(p.PID); err == nil {
			files += count
		} else if !gone(err) {
			open = false
		}
		state.seen[p.Identity()] = c
		m.members = append(m.members, member)
	}
	if state.pss == nil && first || state.pssAge >= pssEvery {
		var sum uint64
		for _, p := range group {
			value, err := n.fs.Proportional(p.PID)
			if err != nil && !gone(err) {
				readable = false
				break
			}
			sum += value
		}
		state.pss, state.pssAge = nil, 0
		if readable && sum > 0 {
			state.pss = &sum
		}
	}
	m.pending = first
	m.Memory, m.Method, m.Virtual, m.Proportional = &resident, "rss", &virtual, state.pss
	m.Processes, m.Children, m.Threads = ptr(len(group)), ptr(len(group)-1), &threads
	if open {
		m.Descriptors = &files
	}
	if !first {
		m.CPU = percent(time.Duration(ticks)*time.Second/procfs.Ticks, elapsed)
	}
	if storage {
		state.read, state.written = state.read+read, state.written+written
		m.Read, m.Written = ptr(state.read), ptr(state.written)
		if !first && elapsed > 0 {
			m.ReadRate, m.WriteRate = ptr(float64(read)/elapsed.Seconds()), ptr(float64(written)/elapsed.Seconds())
		}
	}
	slices.SortFunc(m.members, func(a, b Member) int { return cmp.Compare(a.PID, b.PID) })
}
