// Package procfs reads the Linux process files that resource and port
// monitoring share. It is read-only and never needs elevated permissions.
package procfs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Ticks is USER_HZ. Linux fixes it at 100 for user space on every
// architecture that Go supports.
const Ticks = 100

var errFormat = errors.New("unexpected procfs format")

// FS is a proc mount. Tests point it at a directory with recorded files.
type FS string

const Host FS = "/proc"

func (f FS) path(pid int, name string) string {
	return filepath.Join(string(f), strconv.Itoa(pid), name)
}

func (f FS) Read(name string) ([]byte, error) { return os.ReadFile(filepath.Join(string(f), name)) }

// Process is one consistent read of /proc/PID/stat. PID and Start together
// identify a process, because the kernel can reuse a PID.
type Process struct {
	PID, Parent, Group, Session int
	Name                        string
	State                       byte
	CPU                         uint64 // user and system ticks, without children
	Threads                     int
	Start                       uint64 // ticks since boot
	Virtual, Resident           uint64 // bytes
}

type Identity struct {
	PID   int
	Start uint64
}

func (p Process) Identity() Identity { return Identity{p.PID, p.Start} }

// Dead reports a process that holds no resources any more.
func (p Process) Dead() bool { return p.State == 'Z' || p.State == 'X' }

var page = uint64(os.Getpagesize())

func parseStat(b []byte) (Process, error) {
	// The name can hold spaces and parentheses, so find the last one.
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 1 || end < open {
		return Process{}, errFormat
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(b[:open])))
	f := strings.Fields(string(b[end+1:]))
	if err != nil || len(f) < 22 {
		return Process{}, errFormat
	}
	number := func(field int) uint64 { // numbered as in proc_pid_stat(5)
		n, _ := strconv.ParseUint(f[field-3], 10, 64)
		return n
	}
	return Process{
		PID: pid, Name: string(b[open+1 : end]), State: f[0][0], Parent: int(number(4)), Group: int(number(5)), Session: int(number(6)),
		CPU: number(14) + number(15), Threads: int(number(20)), Start: number(22), Virtual: number(23), Resident: number(24) * page,
	}, nil
}

func (f FS) Stat(pid int) (Process, error) {
	b, err := os.ReadFile(f.path(pid, "stat"))
	if err != nil {
		return Process{}, err
	}
	return parseStat(b)
}

// Title is the name for people. Some runtimes name every main thread alike, so
// the executable says more. It is readable only for processes of this account.
func (f FS) Title(p Process) string {
	if p.Name == "MainThread" {
		if target, err := os.Readlink(f.path(p.PID, "exe")); err == nil {
			return strings.TrimSuffix(filepath.Base(target), " (deleted)")
		}
	}
	return p.Name
}

func (f FS) PIDs() ([]int, error) {
	dir, err := os.Open(string(f))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	pids := make([]int, 0, len(names))
	for _, name := range names {
		if pid, e := strconv.Atoi(name); e == nil {
			pids = append(pids, pid)
		}
	}
	return pids, err
}

// Scan reads every visible process once. A process that exits meanwhile is
// skipped. One scan serves all services.
func (f FS) Scan() ([]Process, error) {
	pids, err := f.PIDs()
	if err != nil {
		return nil, err
	}
	list := make([]Process, 0, len(pids))
	for _, pid := range pids {
		if p, err := f.Stat(pid); err == nil {
			list = append(list, p)
		}
	}
	return list, nil
}

func fields(b []byte) map[string]uint64 {
	values := map[string]uint64{}
	for line := range strings.Lines(string(b)) {
		key, rest, ok := strings.Cut(line, ":")
		if part := strings.Fields(rest); ok && len(part) > 0 {
			if n, err := strconv.ParseUint(part[0], 10, 64); err == nil {
				values[key] = n
			}
		}
	}
	return values
}

// IO holds bytes that reached the storage layer. Reads served from the page
// cache are not included.
type IO struct{ Read, Written uint64 }

// IO needs the permission to trace the process, which the kernel denies for
// processes that changed credentials.
func (f FS) IO(pid int) (IO, error) {
	b, err := os.ReadFile(f.path(pid, "io"))
	if err != nil {
		return IO{}, err
	}
	v := fields(b)
	read, ok := v["read_bytes"]
	written, found := v["write_bytes"]
	if !ok || !found {
		return IO{}, errFormat
	}
	return IO{read, written}, nil
}

// Proportional is the PSS in bytes. The kernel walks the page tables, so
// sample it less often than the resident size.
func (f FS) Proportional(pid int) (uint64, error) {
	b, err := os.ReadFile(f.path(pid, "smaps_rollup"))
	if err != nil {
		return 0, err
	}
	if n, ok := fields(b)["Pss"]; ok {
		return n << 10, nil
	}
	return 0, errFormat
}

func (f FS) Descriptors(pid int) (int, error) {
	dir, err := os.Open(f.path(pid, "fd"))
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	return len(names), err
}

// Sockets lists the socket inodes that a process holds.
func (f FS) Sockets(pid int) ([]uint64, error) {
	path := f.path(pid, "fd")
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	var inodes []uint64
	for _, name := range names {
		target, err := os.Readlink(filepath.Join(path, name))
		if err != nil {
			continue
		}
		if rest, ok := strings.CutPrefix(target, "socket:["); ok {
			if n, err := strconv.ParseUint(strings.TrimSuffix(rest, "]"), 10, 64); err == nil {
				inodes = append(inodes, n)
			}
		}
	}
	return inodes, nil
}

func (f FS) Uptime() (time.Duration, error) {
	b, err := f.Read("uptime")
	if err != nil {
		return 0, err
	}
	first, _, _ := strings.Cut(string(b), " ")
	seconds, err := strconv.ParseFloat(first, 64)
	return time.Duration(seconds * float64(time.Second)), err
}

// Age is the lifetime of a process at the given host uptime.
func (p Process) Age(uptime time.Duration) time.Duration {
	return max(0, uptime-time.Duration(p.Start)*time.Second/Ticks)
}
