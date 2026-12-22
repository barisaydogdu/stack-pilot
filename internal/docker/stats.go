package docker

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Counters is one raw sample of a running container. A nil field was not
// reported by the engine and never stands for zero.
type Counters struct {
	Read             time.Time
	CPU              *uint64 // nanoseconds on all cores
	Memory, Limit    *uint64 // bytes, without reclaimable file cache
	Received, Sent   *uint64
	Fetched, Written *uint64 // block device bytes
	Processes        *int
}

// Sample reads one statistics record on the shared connection. It opens no
// stream and leaves the container unchanged.
func (m *Manager) Sample(ctx context.Context, t Target) (Counters, error) {
	if m == nil {
		return Counters{}, unavailable(unreachable)
	}
	m.mu.Lock()
	api, a := m.api, m.available
	m.mu.Unlock()
	if !a.ok() || api == nil {
		// The monitor owns reconnecting. Sampling only reports the gap.
		return Counters{}, unavailable(unreachable)
	}
	if t.Engine != a.engine {
		return Counters{}, ErrEngine
	}
	if !fullID.MatchString(t.Container) {
		return Counters{}, ErrInvalid
	}
	result, err := api.ContainerStats(ctx, t.Container, client.ContainerStatsOptions{})
	if err != nil {
		return Counters{}, m.failed(api, err, "measure")
	}
	defer result.Body.Close()
	var raw container.StatsResponse
	if err = json.NewDecoder(io.LimitReader(result.Body, 1<<20)).Decode(&raw); err != nil {
		return Counters{}, translate(err, "measure")
	}
	return counters(raw), nil
}

func counters(raw container.StatsResponse) Counters {
	c := Counters{Read: raw.Read}
	if raw.Read.Year() <= 1 {
		return c // The engine returns an empty record for a stopped container.
	}
	if n := raw.CPUStats.CPUUsage.TotalUsage; n > 0 {
		c.CPU = &n
	}
	if usage := raw.MemoryStats.Usage; usage > 0 {
		// The same subtraction as docker stats. cgroup v1 uses the total_ name.
		cache, ok := raw.MemoryStats.Stats["total_inactive_file"]
		if !ok {
			cache = raw.MemoryStats.Stats["inactive_file"]
		}
		if cache < usage {
			usage -= cache
		}
		c.Memory = &usage
		if limit := raw.MemoryStats.Limit; limit > 0 {
			c.Limit = &limit
		}
	}
	if raw.Networks != nil { // absent with host networking
		var rx, tx uint64
		for _, n := range raw.Networks {
			rx, tx = rx+n.RxBytes, tx+n.TxBytes
		}
		c.Received, c.Sent = &rx, &tx
	}
	if list := raw.BlkioStats.IoServiceBytesRecursive; list != nil {
		var read, written uint64
		for _, e := range list {
			switch strings.ToLower(e.Op) {
			case "read":
				read += e.Value
			case "write":
				written += e.Value
			}
		}
		c.Fetched, c.Written = &read, &written
	}
	if n := int(raw.PidsStats.Current); n > 0 {
		c.Processes = &n
	}
	return c
}
