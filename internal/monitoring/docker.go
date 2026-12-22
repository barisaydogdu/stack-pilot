package monitoring

import (
	"context"
	"sync"
	"time"

	"stackpilot/internal/docker"
	"stackpilot/internal/procfs"
	"stackpilot/internal/service"
)

// unlimited is the host memory. Engines report it, or an even larger number,
// for a container without its own limit.
var unlimited = sync.OnceValue(func() uint64 {
	if m, err := procfs.Host.Memory(); err == nil {
		return m.Total
	}
	return 1 << 60
})

type containerSample struct {
	execution string
	counters  docker.Counters
	at        time.Time
}

const containerWorkers = 4

// collectContainers samples each running physical container once, no matter
// how many services or browsers refer to it.
func (m *Manager) collectContainers(ctx context.Context) {
	items, _, err := m.catalog.Services(ctx)
	if err != nil {
		return
	}
	type job struct {
		service   service.Service
		execution string
		uptime    *int64
	}
	jobs := map[string]job{}
	for _, s := range items {
		if s.Docker == nil {
			continue
		}
		if r := m.services.Status(s); r.State == "running" && r.Execution != "" {
			jobs[s.Resource()] = job{s, r.Execution, r.Uptime}
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	next, samples := map[string]*measure{}, map[string]containerSample{}
	limit := make(chan struct{}, containerWorkers)
	for key, j := range jobs {
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }()
			call, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			raw, err := m.services.Sample(call, j.service)
			now := time.Now()
			result := &measure{execution: j.execution, at: now}
			if err != nil {
				result.problem = err.Error()
			} else {
				before, ok := m.before[key]
				result = derive(raw, before, ok && before.execution == j.execution, now)
				result.execution = j.execution
			}
			mu.Lock()
			defer mu.Unlock()
			next[key] = result
			if err == nil {
				samples[key] = containerSample{j.execution, raw, now}
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	m.before = samples
	now := time.Now()
	for key, r := range next {
		if r.problem == "" {
			m.history.add(key, r.execution, now, r.sample())
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settings.Enabled {
		m.containers = next
	}
}

// derive uses the engine's own timestamps, because a response can be delayed.
// CPU has the same normalization as native processes.
func derive(raw docker.Counters, before containerSample, comparable bool, now time.Time) *measure {
	m := &measure{at: now, pending: !comparable}
	m.Method, m.Memory, m.Processes = "container", raw.Memory, raw.Processes
	m.Received, m.Sent, m.Read, m.Written = raw.Received, raw.Sent, raw.Fetched, raw.Written
	if raw.CPU == nil && raw.Memory == nil {
		m.problem = "Docker returned no statistics for this container"
		return m
	}
	if raw.Limit != nil && *raw.Limit < unlimited() {
		m.Limit = raw.Limit
		if raw.Memory != nil {
			m.Share = ptr(float64(*raw.Memory) / float64(*raw.Limit) * 100)
		}
	}
	if !comparable {
		return m
	}
	elapsed := raw.Read.Sub(before.counters.Read)
	if elapsed <= 0 {
		return m
	}
	old := before.counters
	if raw.CPU != nil && old.CPU != nil && *raw.CPU >= *old.CPU {
		m.CPU = percent(time.Duration(*raw.CPU-*old.CPU), elapsed)
	}
	m.ReceiveRate, m.SendRate = rate(old.Received, raw.Received, elapsed), rate(old.Sent, raw.Sent, elapsed)
	m.ReadRate, m.WriteRate = rate(old.Fetched, raw.Fetched, elapsed), rate(old.Written, raw.Written, elapsed)
	return m
}
