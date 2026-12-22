// Package monitoring measures the host, managed process groups and registered
// containers. It only reads and never owns or signals a process.
package monitoring

import (
	"math"
	"time"
)

// Usage describes one physical resource holder. Null means not measured and
// never stands for zero. CPU uses 100 for one fully used logical CPU.
type Usage struct {
	CPU          *float64 `json:"cpu_percent"`
	HostCPU      *float64 `json:"cpu_host_percent"` // share of all logical CPUs
	Memory       *uint64  `json:"memory_bytes"`
	Method       string   `json:"memory_method,omitempty"` // rss or container
	Proportional *uint64  `json:"memory_pss_bytes"`
	Virtual      *uint64  `json:"virtual_bytes"`
	Limit        *uint64  `json:"memory_limit_bytes"`
	Share        *float64 `json:"memory_limit_percent"`
	Processes    *int     `json:"process_count"`
	Children     *int     `json:"child_count"`
	Threads      *int     `json:"thread_count"`
	Descriptors  *int     `json:"open_files"`
	Read         *uint64  `json:"disk_read_bytes"`
	Written      *uint64  `json:"disk_write_bytes"`
	ReadRate     *float64 `json:"disk_read_rate"`
	WriteRate    *float64 `json:"disk_write_rate"`
	Received     *uint64  `json:"network_receive_bytes"`
	Sent         *uint64  `json:"network_send_bytes"`
	ReceiveRate  *float64 `json:"network_receive_rate"`
	SendRate     *float64 `json:"network_send_rate"`
}

// ServiceUsage is the reusable contract for tables and the future graph.
type ServiceUsage struct {
	Usage
	Service   string `json:"service_id"`
	Workspace string `json:"workspace_id"`
	Name      string `json:"name"`
	Mode      string `json:"execution_mode"`
	State     string `json:"state"`
	Execution string `json:"execution_id,omitempty"`
	// Status is measured, pending, stopped, unavailable or unsupported.
	Status string `json:"measurement"`
	Reason string `json:"reason,omitempty"`
	// Resource is equal for services that share one physical container.
	Resource string     `json:"resource_id"`
	Shared   bool       `json:"shared"`
	Uptime   *int64     `json:"uptime_seconds"`
	Restarts *int       `json:"restart_count"`
	Sampled  *time.Time `json:"sampled_at"`
	High     bool       `json:"high_usage"` // an active service warning exists
}

type Totals struct {
	CPU         *float64 `json:"cpu_percent"`
	HostCPU     *float64 `json:"cpu_host_percent"`
	Memory      *uint64  `json:"memory_bytes"`
	Processes   int      `json:"process_count"`
	Services    int      `json:"running_services"`
	Containers  int      `json:"running_containers"`
	ReadRate    *float64 `json:"disk_read_rate"`
	WriteRate   *float64 `json:"disk_write_rate"`
	ReceiveRate *float64 `json:"container_receive_rate"`
	SendRate    *float64 `json:"container_send_rate"`
	TopCPU      string   `json:"top_cpu_service_id,omitempty"`
	TopMemory   string   `json:"top_memory_service_id,omitempty"`
	TopGrowth   string   `json:"top_growth_service_id,omitempty"`
	Growth      *float64 `json:"top_growth_bytes"`
	// Unmeasured counts running resources that are missing from the sums.
	Unmeasured int `json:"unmeasured"`
	// Shared counts containers that several services register.
	Shared int `json:"shared_resources"`
}

func ptr[T any](v T) *T { return &v }

// rate returns a per-second value, or nil for a first sample, a counter
// reset or an interval without duration.
func rate(before, now *uint64, elapsed time.Duration) *float64 {
	if before == nil || now == nil || *now < *before || elapsed <= 0 {
		return nil
	}
	return ptr(float64(*now-*before) / elapsed.Seconds())
}

// percent converts used CPU time into the percentage of one logical CPU.
func percent(used, elapsed time.Duration) *float64 {
	if used < 0 || elapsed <= 0 {
		return nil
	}
	return ptr(float64(used) / float64(elapsed) * 100)
}

func scale(v *float64, by float64) *float64 {
	if v == nil || by <= 0 {
		return nil
	}
	return ptr(*v / by)
}

func plus[T uint64 | float64](sum **T, v *T) {
	if v == nil {
		return
	}
	if *sum == nil {
		*sum = new(T)
	}
	**sum += *v
}

func (u Usage) sample() values {
	v := missing()
	for i, p := range map[int]*float64{cpu: u.CPU, diskRead: u.ReadRate, diskWrite: u.WriteRate, netReceive: u.ReceiveRate, netSend: u.SendRate} {
		if p != nil && !math.IsInf(*p, 0) {
			v[i] = *p
		}
	}
	if u.Memory != nil {
		v[memory] = float64(*u.Memory)
	}
	if u.Processes != nil {
		v[processes] = float64(*u.Processes)
	}
	return v
}

// aggregate sums physical resources. Several services on one container count
// once.
func aggregate(list []ServiceUsage, cores int) Totals {
	var t Totals
	seen := map[string]bool{}
	var topCPU float64
	var topMemory uint64
	for _, s := range list {
		if s.Status != "measured" && s.Status != "pending" && s.Status != "unavailable" {
			continue
		}
		t.Services++
		if seen[s.Resource] {
			continue
		}
		seen[s.Resource] = true
		if s.Mode == "docker" {
			t.Containers++
		}
		if s.Shared {
			t.Shared++
		}
		if s.CPU == nil || s.Memory == nil {
			t.Unmeasured++
		}
		plus(&t.CPU, s.CPU)
		plus(&t.Memory, s.Memory)
		plus(&t.ReadRate, s.ReadRate)
		plus(&t.WriteRate, s.WriteRate)
		plus(&t.ReceiveRate, s.ReceiveRate)
		plus(&t.SendRate, s.SendRate)
		if s.Processes != nil {
			t.Processes += *s.Processes
		}
		if s.CPU != nil && (t.TopCPU == "" || *s.CPU > topCPU) {
			t.TopCPU, topCPU = s.Service, *s.CPU
		}
		if s.Memory != nil && (t.TopMemory == "" || *s.Memory > topMemory) {
			t.TopMemory, topMemory = s.Service, *s.Memory
		}
	}
	t.HostCPU = scale(t.CPU, float64(cores))
	return t
}

func (t Totals) sample() values {
	u := Usage{CPU: t.CPU, Memory: t.Memory, ReadRate: t.ReadRate, WriteRate: t.WriteRate, ReceiveRate: t.ReceiveRate, SendRate: t.SendRate}
	if t.Services > 0 {
		u.Processes = &t.Processes
	}
	return u.sample()
}
