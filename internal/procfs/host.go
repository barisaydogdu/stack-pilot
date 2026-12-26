package procfs

import (
	"strconv"
	"strings"
)

// Times are the cumulative ticks of one CPU line in /proc/stat. User already
// contains guest time.
type Times struct{ User, System, Idle, Wait, Steal uint64 }

func (t Times) Total() uint64 { return t.User + t.System + t.Idle + t.Wait + t.Steal }

// CPU returns the aggregate line first and then every online core by name.
func (f FS) CPU() (Times, map[string]Times, error) {
	b, err := f.Read("stat")
	if err != nil {
		return Times{}, nil, err
	}
	var all Times
	cores := map[string]Times{}
	for line := range strings.Lines(string(b)) {
		part := strings.Fields(line)
		if len(part) < 5 || !strings.HasPrefix(part[0], "cpu") {
			continue
		}
		at := func(i int) uint64 {
			if i >= len(part) {
				return 0
			}
			n, _ := strconv.ParseUint(part[i], 10, 64)
			return n
		}
		t := Times{User: at(1) + at(2), System: at(3) + at(6) + at(7), Idle: at(4), Wait: at(5), Steal: at(8)}
		if part[0] == "cpu" {
			all = t
		} else {
			cores[strings.TrimPrefix(part[0], "cpu")] = t
		}
	}
	if all.Total() == 0 {
		return all, nil, errFormat
	}
	return all, cores, nil
}

// Memory holds bytes. Available is the kernel's estimate of memory that new
// applications can use without swapping, which includes reclaimable cache.
type Memory struct{ Total, Available, SwapTotal, SwapFree uint64 }

func (f FS) Memory() (Memory, error) {
	b, err := f.Read("meminfo")
	if err != nil {
		return Memory{}, err
	}
	v := fields(b)
	available, ok := v["MemAvailable"]
	if !ok || v["MemTotal"] == 0 {
		return Memory{}, errFormat
	}
	return Memory{v["MemTotal"] << 10, available << 10, v["SwapTotal"] << 10, v["SwapFree"] << 10}, nil
}

func (f FS) Load() ([3]float64, error) {
	var load [3]float64
	b, err := f.Read("loadavg")
	if err != nil {
		return load, err
	}
	part := strings.Fields(string(b))
	if len(part) < 3 {
		return load, errFormat
	}
	for i := range load {
		if load[i], err = strconv.ParseFloat(part[i], 64); err != nil {
			return load, err
		}
	}
	return load, nil
}

type Traffic struct{ Received, Sent uint64 }

// Interfaces reads the counters of the network namespace of this process.
func (f FS) Interfaces() (map[string]Traffic, error) {
	b, err := f.Read("net/dev")
	if err != nil {
		return nil, err
	}
	list := map[string]Traffic{}
	for line := range strings.Lines(string(b)) {
		name, rest, ok := strings.Cut(line, ":")
		part := strings.Fields(rest)
		if !ok || len(part) < 9 {
			continue
		}
		received, err := strconv.ParseUint(part[0], 10, 64)
		sent, e := strconv.ParseUint(part[8], 10, 64)
		if err == nil && e == nil {
			list[strings.TrimSpace(name)] = Traffic{received, sent}
		}
	}
	return list, nil
}
