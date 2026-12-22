package monitoring

import (
	"math"
	"slices"
	"sync"
	"time"
)

// Metrics of a series, in storage order.
const (
	cpu = iota
	memory
	diskRead
	diskWrite
	netReceive
	netSend
	processes
	width
)

var metricNames = [width]string{"cpu_percent", "memory_bytes", "disk_read_rate", "disk_write_rate", "network_receive_rate", "network_send_rate", "process_count"}

// values uses NaN for a measurement that was not available.
type values [width]float64

func missing() values {
	var v values
	for i := range v {
		v[i] = math.NaN()
	}
	return v
}

type bucket struct {
	at            int64 // Unix milliseconds of the first sample
	generation    uint32
	low, high     values
	sum           values
	count         [width]uint32
	first, latest int64
}

func newBucket(at int64, generation uint32) bucket {
	return bucket{at: at, first: at, latest: at, generation: generation, low: missing(), high: missing()}
}

func (b *bucket) add(v values, at int64) {
	b.latest = at
	for i, x := range v {
		if math.IsNaN(x) {
			continue
		}
		if b.count[i] == 0 || x < b.low[i] {
			b.low[i] = x
		}
		if b.count[i] == 0 || x > b.high[i] {
			b.high[i] = x
		}
		b.sum[i] += x
		b.count[i]++
	}
}

func (b *bucket) merge(o bucket) {
	b.latest = o.latest
	for i := range b.count {
		if o.count[i] == 0 {
			continue
		}
		if b.count[i] == 0 || o.low[i] < b.low[i] {
			b.low[i] = o.low[i]
		}
		if b.count[i] == 0 || o.high[i] > b.high[i] {
			b.high[i] = o.high[i]
		}
		b.sum[i] += o.sum[i]
		b.count[i] += o.count[i]
	}
}

type raw struct {
	at         int64
	generation uint32
	v          values
}

const (
	fineWindow = 5 * time.Minute
	coarseStep = 10 * time.Second
	maxFine    = 300 // five minutes at one sample per second
	maxPoints  = 180
	rawBytes   = 8 + 8 + width*8
	coarse     = 5*8 + width*28
)

// ring overwrites the oldest entry once it holds limit entries.
type ring[T any] struct {
	items []T
	start int
}

func (r *ring[T]) push(v T, limit int) {
	if len(r.items) < limit {
		if r.start != 0 { // the limit grew after the ring wrapped
			r.items = append(slices.Clone(r.items[r.start:]), r.items[:r.start]...)
			r.start = 0
		}
		r.items = append(r.items, v)
		return
	}
	r.items[r.start] = v
	r.start = (r.start + 1) % len(r.items)
}

func (r *ring[T]) last() *T {
	if len(r.items) == 0 {
		return nil
	}
	return &r.items[(r.start+len(r.items)-1)%len(r.items)]
}

func (r *ring[T]) each(fn func(T)) {
	for i := range r.items {
		fn(r.items[(r.start+i)%len(r.items)])
	}
}

// series keeps recent samples at full resolution and older ones as buckets
// with minimum, maximum and average, so that short spikes stay visible.
type series struct {
	execution  string
	generation uint32
	breaks     []int64 // starts of later executions
	fine       ring[raw]
	old        ring[bucket]
	updated    int64
}

func (s *series) size() int { return len(s.fine.items)*rawBytes + len(s.old.items)*coarse + 128 }

type history struct {
	mu        sync.Mutex
	series    map[string]*series
	retention time.Duration
	budget    int
}

func (h *history) configure(retention time.Duration, budget int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.retention, h.budget = retention, budget
	for key, s := range h.series { // Smaller limits apply to existing data now.
		limit := int(retention / coarseStep)
		if len(s.old.items) > limit {
			kept := make([]bucket, 0, len(s.old.items))
			s.old.each(func(b bucket) { kept = append(kept, b) })
			s.old = ring[bucket]{items: slices.Clone(kept[len(kept)-limit:])}
		}
		h.series[key] = s
	}
	h.evict()
}

// add appends one sample. A new execution starts a new generation, so charts
// never join two processes.
func (h *history) add(key, execution string, at time.Time, v values) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.series[key]
	if s == nil {
		s = &series{execution: execution}
		h.series[key] = s
	}
	now := at.UnixMilli()
	if s.execution != execution {
		s.execution = execution
		s.generation++
		s.breaks = append(s.breaks, now)
		if len(s.breaks) > 64 {
			s.breaks = s.breaks[1:]
		}
	}
	s.updated = now
	s.fine.push(raw{now, s.generation, v}, maxFine)
	slot := now - now%coarseStep.Milliseconds()
	last := s.old.last()
	if last == nil || last.at-last.at%coarseStep.Milliseconds() != slot || last.generation != s.generation {
		s.old.push(newBucket(now, s.generation), int(h.retention/coarseStep))
		last = s.old.last()
	}
	last.add(v, now)
	h.evict()
}

// evict drops whole series, least recently updated first, above the budget.
func (h *history) evict() {
	total := 0
	for _, s := range h.series {
		total += s.size()
	}
	for total > h.budget && len(h.series) > 1 {
		oldest := ""
		for key, s := range h.series {
			if oldest == "" || s.updated < h.series[oldest].updated || s.updated == h.series[oldest].updated && key < oldest {
				oldest = key
			}
		}
		total -= h.series[oldest].size()
		delete(h.series, oldest)
	}
}

// prune forgets series without a sample inside the retention window.
func (h *history) prune(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	limit := now.Add(-h.retention).UnixMilli()
	for key, s := range h.series {
		if s.updated < limit {
			delete(h.series, key)
		}
	}
}

// Point summarizes the samples of one step. Each metric is [average, minimum,
// maximum] or null. A point with Gap marks time without any measurement.
type Point struct {
	Time       int64                 `json:"t"`
	Generation uint32                `json:"generation"`
	Gap        bool                  `json:"gap,omitempty"`
	Values     map[string][3]float64 `json:"values"`
}

type Series struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Restarts are the first samples of later executions.
	Restarts []int64 `json:"restarts"`
	Points   []Point `json:"points"`
}

func (h *history) query(key string, now time.Time, span time.Duration, limit int) ([]Point, []int64, time.Duration) {
	limit = max(10, min(limit, maxPoints))
	h.mu.Lock()
	defer h.mu.Unlock()
	from := now.Add(-span).UnixMilli()
	step := max(span/time.Duration(limit), time.Second)
	s := h.series[key]
	points, breaks := []Point{}, []int64{}
	if s == nil {
		return points, breaks, step
	}
	var merged []bucket
	push := func(b bucket) {
		if b.at < from {
			return
		}
		if n := len(merged); n > 0 {
			last := &merged[n-1]
			if last.generation == b.generation && b.at/step.Milliseconds() == last.at/step.Milliseconds() {
				last.merge(b)
				return
			}
		}
		merged = append(merged, b)
	}
	if span <= fineWindow {
		s.fine.each(func(r raw) {
			b := newBucket(r.at, r.generation)
			b.add(r.v, r.at)
			push(b)
		})
	} else {
		s.old.each(push)
	}
	// Samplers run at most once a minute. A longer silence than several steps
	// means that nothing was measured.
	silence := max(3*step, 3*coarseStep).Milliseconds()
	if span <= fineWindow {
		silence = max(4*typical(merged), 2*step.Milliseconds())
	}
	for i, b := range merged {
		if i > 0 && b.at-merged[i-1].latest > silence {
			points = append(points, Point{Time: merged[i-1].latest + 1, Generation: b.generation, Gap: true, Values: map[string][3]float64{}})
		}
		p := Point{Time: b.at, Generation: b.generation, Values: map[string][3]float64{}}
		for m, n := range b.count {
			if n > 0 {
				p.Values[metricNames[m]] = [3]float64{round(b.sum[m] / float64(n)), round(b.low[m]), round(b.high[m])}
			}
		}
		points = append(points, p)
	}
	for _, at := range s.breaks {
		if at >= from {
			breaks = append(breaks, at)
		}
	}
	return points, breaks, step
}

// typical is the median distance between samples.
func typical(list []bucket) int64 {
	if len(list) < 2 {
		return 0
	}
	gaps := make([]int64, 0, len(list)-1)
	for i := 1; i < len(list); i++ {
		gaps = append(gaps, list[i].at-list[i-1].latest)
	}
	slices.Sort(gaps)
	return gaps[len(gaps)/2]
}

func round(x float64) float64 { return math.Round(x*100) / 100 }

// growth is the rise of the memory floor during the window in bytes. The
// floor ignores the sawtooth of garbage collectors. It needs samples of one
// execution across the whole window.
func (h *history) growth(key string, now time.Time, window time.Duration) (float64, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.series[key]
	if s == nil {
		return 0, false
	}
	from, quarter := now.Add(-window).UnixMilli(), window.Milliseconds()/4
	var early, late float64
	var before, after int
	oldest := now.UnixMilli()
	s.old.each(func(b bucket) {
		if b.generation != s.generation || b.count[memory] == 0 {
			return
		}
		oldest = min(oldest, b.at)
		low := b.low[memory]
		switch {
		case b.at < from:
		case b.at < from+quarter:
			if before == 0 || low < early {
				early = low
			}
			before++
		case b.at >= now.UnixMilli()-quarter:
			if after == 0 || low < late {
				late = low
			}
			after++
		}
	})
	if oldest > from+coarseStep.Milliseconds() || before == 0 || after == 0 {
		return 0, false
	}
	return late - early, true
}
