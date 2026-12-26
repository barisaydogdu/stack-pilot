package monitoring

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"stackpilot/internal/procfs"
)

type Core struct {
	ID      string   `json:"id"`
	Percent *float64 `json:"percent"`
}

// HostCPU uses the share of all logical CPUs, so 100 is the maximum. Service
// usage has the other normalization.
type HostCPU struct {
	Logical int      `json:"logical_cpus"`
	Percent *float64 `json:"percent"`
	User    *float64 `json:"user_percent"`
	System  *float64 `json:"system_percent"`
	Idle    *float64 `json:"idle_percent"`
	Wait    *float64 `json:"iowait_percent"`
	Cores   []Core   `json:"cores"`
}

type HostMemory struct {
	Total       uint64  `json:"total_bytes"`
	Available   uint64  `json:"available_bytes"`
	Used        uint64  `json:"used_bytes"`
	Percent     float64 `json:"percent"`
	SwapTotal   uint64  `json:"swap_total_bytes"`
	SwapUsed    uint64  `json:"swap_used_bytes"`
	SwapPercent float64 `json:"swap_percent"`
}

type Disk struct {
	Path      string  `json:"path"`
	Total     uint64  `json:"total_bytes"`
	Used      uint64  `json:"used_bytes"`
	Available uint64  `json:"available_bytes"`
	Percent   float64 `json:"percent"`
}

type Interface struct {
	Name        string   `json:"name"`
	Physical    bool     `json:"physical"`
	Counted     bool     `json:"counted"`
	Received    uint64   `json:"receive_bytes"`
	Sent        uint64   `json:"send_bytes"`
	ReceiveRate *float64 `json:"receive_rate"`
	SendRate    *float64 `json:"send_rate"`
}

type HostNetwork struct {
	// Basis is physical, or active when no interface has a hardware device.
	Basis       string      `json:"basis"`
	Received    uint64      `json:"receive_bytes"`
	Sent        uint64      `json:"send_bytes"`
	ReceiveRate *float64    `json:"receive_rate"`
	SendRate    *float64    `json:"send_rate"`
	Interfaces  []Interface `json:"interfaces"`
}

type System struct {
	Uptime       *int64 `json:"uptime_seconds"`
	OS           string `json:"os"`
	Kernel       string `json:"kernel"`
	Architecture string `json:"architecture"`
}

// Own is the cost of StackPilot itself.
type Own struct {
	CPU        *float64 `json:"cpu_percent"`
	Memory     *uint64  `json:"memory_bytes"`
	Goroutines int      `json:"goroutines"`
}

// Host fields are null when Linux does not provide them.
type Host struct {
	Sampled *time.Time   `json:"sampled_at"`
	CPU     *HostCPU     `json:"cpu"`
	Memory  *HostMemory  `json:"memory"`
	Load    *[3]float64  `json:"load_average"`
	Disks   []Disk       `json:"disks"`
	Network *HostNetwork `json:"network"`
	System  System       `json:"system"`
	Own     Own          `json:"stackpilot"`
	// Other estimates the CPU use of everything that StackPilot does not
	// manage, in percent of one logical CPU.
	Other *float64 `json:"unmanaged_cpu_percent"`
}

type hostState struct {
	fs     procfs.FS
	net    string // /sys/class/net
	system System
	last   time.Time
	cpu    procfs.Times
	cores  map[string]procfs.Times
	links  map[string]procfs.Traffic
	own    *uint64
}

func describeSystem() System {
	s := System{OS: "Linux", Architecture: runtime.GOARCH}
	var name unix.Utsname
	if unix.Uname(&name) == nil {
		s.Kernel = unix.ByteSliceToString(name.Release[:])
	}
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for line := range strings.Lines(string(b)) {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "PRETTY_NAME="); ok {
				s.OS = strings.Trim(value, `"'`)
			}
		}
	}
	return s
}

func share(now, before, total uint64) *float64 {
	if now < before || total == 0 {
		return nil
	}
	return ptr(float64(now-before) / float64(total) * 100)
}

func busy(now, before procfs.Times) *float64 {
	if now.Total() <= before.Total() || before.Total() == 0 {
		return nil
	}
	total := now.Total() - before.Total()
	rest := now.Idle + now.Wait
	if rest < before.Idle+before.Wait { // iowait can decrease
		return nil
	}
	return ptr(max(0, 100-float64(rest-before.Idle-before.Wait)/float64(total)*100))
}

func (h *hostState) sample(now time.Time) Host {
	at := now.UTC()
	host := Host{Sampled: &at, System: h.system, Disks: []Disk{}, Own: Own{Goroutines: runtime.NumGoroutine()}}
	elapsed := now.Sub(h.last)
	first := h.last.IsZero()
	h.last = now
	if all, cores, err := h.fs.CPU(); err == nil {
		c := &HostCPU{Logical: len(cores), Percent: busy(all, h.cpu), Cores: []Core{}}
		if c.Percent != nil {
			total := all.Total() - h.cpu.Total()
			c.User, c.System = share(all.User, h.cpu.User, total), share(all.System, h.cpu.System, total)
			c.Idle, c.Wait = share(all.Idle, h.cpu.Idle, total), share(all.Wait, h.cpu.Wait, total)
		}
		for id, t := range cores {
			c.Cores = append(c.Cores, Core{id, busy(t, h.cores[id])})
		}
		slices.SortFunc(c.Cores, func(a, b Core) int {
			x, _ := strconv.Atoi(a.ID)
			y, _ := strconv.Atoi(b.ID)
			return cmp.Compare(x, y)
		})
		host.CPU = c
		h.cpu, h.cores = all, cores
	}
	if m, err := h.fs.Memory(); err == nil {
		used := m.Total - min(m.Available, m.Total)
		host.Memory = &HostMemory{Total: m.Total, Available: m.Available, Used: used, Percent: float64(used) / float64(m.Total) * 100, SwapTotal: m.SwapTotal, SwapUsed: m.SwapTotal - min(m.SwapFree, m.SwapTotal)}
		if m.SwapTotal > 0 {
			host.Memory.SwapPercent = float64(host.Memory.SwapUsed) / float64(m.SwapTotal) * 100
		}
	}
	if load, err := h.fs.Load(); err == nil {
		host.Load = &load
	}
	if links, err := h.fs.Interfaces(); err == nil {
		host.Network = h.network(links, elapsed, first)
		h.links = links
	}
	if up, err := h.fs.Uptime(); err == nil {
		host.System.Uptime = ptr(int64(up / time.Second))
	}
	if p, err := h.fs.Stat(os.Getpid()); err == nil {
		host.Own.Memory = &p.Resident
		if h.own != nil && p.CPU >= *h.own {
			host.Own.CPU = percent(time.Duration(p.CPU-*h.own)*time.Second/procfs.Ticks, elapsed)
		}
		h.own = &p.CPU
	}
	return host
}

// network counts hardware interfaces only. Traffic of bridges, virtual pairs
// and tunnels also crosses a hardware interface or never leaves the host.
func (h *hostState) network(links map[string]procfs.Traffic, elapsed time.Duration, first bool) *HostNetwork {
	n := &HostNetwork{Basis: "active", Interfaces: []Interface{}}
	for name, t := range links {
		_, err := os.Stat(filepath.Join(h.net, name, "device"))
		i := Interface{Name: name, Physical: err == nil, Received: t.Received, Sent: t.Sent}
		if before, ok := h.links[name]; ok && !first {
			i.ReceiveRate, i.SendRate = rate(&before.Received, &t.Received, elapsed), rate(&before.Sent, &t.Sent, elapsed)
		}
		if i.Physical {
			n.Basis = "physical"
		}
		n.Interfaces = append(n.Interfaces, i)
	}
	for k := range n.Interfaces {
		i := &n.Interfaces[k]
		if i.Counted = i.Physical; n.Basis == "active" {
			// Virtual machines and containers may expose no device link.
			i.Counted = i.Name != "lo" && !slices.ContainsFunc([]string{"docker", "br-", "veth", "virbr", "tun", "tap", "wg"}, func(p string) bool { return strings.HasPrefix(i.Name, p) })
		}
		if i.Counted {
			n.Received, n.Sent = n.Received+i.Received, n.Sent+i.Sent
			plus(&n.ReceiveRate, i.ReceiveRate)
			plus(&n.SendRate, i.SendRate)
		}
	}
	slices.SortFunc(n.Interfaces, func(a, b Interface) int { return cmp.Compare(a.Name, b.Name) })
	return n
}

// disks reads the filesystems of the given paths once each. A stalled network
// mount blocks only the loop that calls this.
func disks(paths []string) []Disk {
	list := []Disk{}
	seen := map[unix.Fsid]bool{}
	for _, path := range paths {
		var s unix.Statfs_t
		if unix.Statfs(path, &s) != nil || seen[s.Fsid] || s.Blocks == 0 {
			continue
		}
		seen[s.Fsid] = true
		size := uint64(s.Bsize)
		d := Disk{Path: path, Total: s.Blocks * size, Used: (s.Blocks - s.Bfree) * size, Available: s.Bavail * size}
		if d.Used+d.Available > 0 { // like df, without blocks reserved for root
			d.Percent = float64(d.Used) / float64(d.Used+d.Available) * 100
		}
		list = append(list, d)
	}
	return list
}
