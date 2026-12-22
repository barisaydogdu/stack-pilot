package monitoring

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/procfs"
	"stackpilot/internal/service"
)

// Manager runs one loop per data source. A slow source delays only itself,
// and all readers share the latest samples.
type Manager struct {
	services *service.Manager
	hub      *events.Hub
	catalog  *service.Catalog
	log      *slog.Logger
	history  *history
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	paths    []string

	// Owned by the native loop.
	host   hostState
	native natives
	alerts alerts
	runs   map[string]run

	// Owned by the container loop.
	before map[string]containerSample

	configuring sync.Mutex // orders read-modify-write of the settings

	mu         sync.RWMutex
	settings   Settings
	changed    chan struct{} // closed when settings change
	hostNow    Host
	disks      []Disk
	usage      map[string]*measure // native groups by service
	containers map[string]*measure // by resource
	restarts   map[string]int
	totals     map[string]Totals // by workspace
	warnings   []Warning
	timings    map[string]float64 // milliseconds of the last collection
}

type run struct {
	execution string
	restarts  int
}

func New(services *service.Manager, logger *slog.Logger, home string) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	settings, err := loadSettings(ctx, services.Database())
	if err != nil {
		logger.Warn("monitoring settings are invalid, using defaults", "error", err)
	}
	m := &Manager{
		services: services, hub: services.Logs().Hub, catalog: services.Catalog(ctx), log: logger, ctx: ctx, cancel: cancel, paths: []string{"/", home},
		history: &history{series: map[string]*series{}}, host: hostState{fs: procfs.Host, net: "/sys/class/net", system: describeSystem()},
		native: natives{fs: procfs.Host, states: map[string]*groupState{}}, alerts: alerts{map[string]*watch{}}, runs: map[string]run{}, before: map[string]containerSample{},
		settings: settings, changed: make(chan struct{}), usage: map[string]*measure{}, containers: map[string]*measure{}, restarts: map[string]int{}, totals: map[string]Totals{},
		warnings: []Warning{}, timings: map[string]float64{}, disks: []Disk{},
	}
	m.history.configure(time.Duration(settings.Retention)*time.Minute, settings.Budget<<20)
	return m
}

// Start launches the sampling loops.
func (m *Manager) Start() {
	m.Loop("native", func(s Settings) int { return s.Native }, m.collect)
	m.Loop("containers", func(s Settings) int { return s.Docker }, m.collectContainers)
	m.Loop("disks", func(Settings) int { return 15 }, func(context.Context) {
		list := disks(m.paths)
		m.mu.Lock()
		m.disks = list
		m.mu.Unlock()
	})
}

// Loop repeats one collection until Close. The next interval starts after the
// previous collection has finished, so the same source never overlaps.
func (m *Manager) Loop(name string, interval func(Settings) int, collect func(context.Context)) {
	m.wg.Go(func() {
		for {
			m.mu.RLock()
			s, changed := m.settings, m.changed
			m.mu.RUnlock()
			started := time.Now()
			if s.Enabled {
				collect(m.ctx)
				m.mu.Lock()
				m.timings[name] = round(float64(time.Since(started).Microseconds()) / 1000)
				m.mu.Unlock()
			}
			timer := time.NewTimer(max(100*time.Millisecond, every(interval(s))-time.Since(started)))
			select {
			case <-m.ctx.Done():
				timer.Stop()
				return
			case <-changed:
				timer.Stop()
			case <-timer.C:
			}
		}
	})
}

func (m *Manager) Close() { m.cancel(); m.wg.Wait() }

func (m *Manager) Catalog() *service.Catalog { return m.catalog }

func (m *Manager) Settings() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings.clone()
}

func (s Settings) clone() Settings {
	list := map[string]Rule{}
	for k, v := range s.Rules {
		list[k] = v
	}
	s.Rules = list
	return s
}

// Configure validates, stores and applies new settings.
func (m *Manager) Configure(ctx context.Context, s Settings) error {
	if err := s.validate(); err != nil {
		return err
	}
	if err := saveSettings(ctx, m.services.Database(), s); err != nil {
		return err
	}
	m.history.configure(time.Duration(s.Retention)*time.Minute, s.Budget<<20)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.settings = s.clone()
	if !s.Enabled {
		m.usage, m.containers, m.totals = map[string]*measure{}, map[string]*measure{}, map[string]Totals{}
		m.hostNow, m.warnings = Host{}, []Warning{}
	}
	close(m.changed)
	m.changed = make(chan struct{})
	return nil
}

func cores(h Host) int {
	if h.CPU == nil || h.CPU.Logical == 0 {
		return 0
	}
	return h.CPU.Logical
}

// collect samples the host and all native groups, then derives aggregates,
// history and warnings from the same instant.
func (m *Manager) collect(ctx context.Context) {
	now := time.Now()
	live := m.services.Live()
	host := m.host.sample(now)
	native := m.native.sample(live, cores(host), now)
	items, names, err := m.catalog.Services(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.log.Warn("monitoring could not read services", "error", err)
		}
		return
	}
	current := map[string]run{}
	restarts := map[string]int{}
	for _, l := range live {
		r, ok := m.runs[l.Service]
		if ok && r.execution != l.Execution {
			r.restarts++
		}
		r.execution = l.Execution
		m.runs[l.Service] = r
	}
	for _, s := range items {
		if r, ok := m.runs[s.ID]; ok { // forget removed services
			current[s.ID], restarts[s.ID] = r, r.restarts
		}
	}
	m.runs = current

	m.mu.Lock()
	host.Disks = m.disks
	m.usage, m.restarts = native, restarts
	m.mu.Unlock()

	list := m.assemble(items, cores(host))
	all := aggregate(list, cores(host))
	if host.CPU != nil && host.CPU.Percent != nil && host.Own.CPU != nil && all.Unmeasured == 0 {
		used := *host.CPU.Percent * float64(host.CPU.Logical)
		if all.CPU != nil {
			used -= *all.CPU
		}
		host.Other = ptr(max(0, used-*host.Own.CPU))
	}
	for _, l := range live {
		if u := native[l.Service]; u.problem == "" {
			m.history.add("service/"+l.Service, l.Execution, now, u.sample())
		}
	}
	m.history.add("host", "", now, hostSample(host))
	totals := map[string]Totals{}
	groups := map[string][]ServiceUsage{}
	for _, s := range list {
		groups[s.Workspace] = append(groups[s.Workspace], s)
	}
	window := every(m.Settings().Rules["service_memory_growth"].Duration)
	growth := map[string]*float64{}
	for id := range names {
		t := aggregate(groups[id], cores(host))
		for _, s := range groups[id] {
			if s.Status != "measured" {
				continue
			}
			if g, ok := m.history.growth(s.key(), now, window); ok {
				growth[s.Service] = &g
				if g > 0 && (t.Growth == nil || g > *t.Growth) {
					t.Growth, t.TopGrowth = ptr(g), s.Service
				}
			}
		}
		totals[id] = t
		if t.Services > 0 {
			m.history.add("workspace/"+id, "", now, t.sample())
		}
	}
	m.history.prune(now)
	m.warn(now, host, list, names, totals, growth)

	m.mu.Lock()
	m.hostNow, m.totals = host, totals
	if !m.settings.Enabled { // disabled during this collection
		m.hostNow, m.totals = Host{}, map[string]Totals{}
	}
	m.mu.Unlock()
	m.publish(host, groups, names, totals)
}

func hostSample(h Host) values {
	u := Usage{}
	if h.CPU != nil {
		u.CPU = h.CPU.Percent
	}
	if h.Memory != nil {
		u.Memory = &h.Memory.Used
	}
	if h.Network != nil {
		u.ReceiveRate, u.SendRate = h.Network.ReceiveRate, h.Network.SendRate
	}
	return u.sample()
}

func (s ServiceUsage) key() string {
	if s.Resource != s.Service {
		return s.Resource
	}
	return "service/" + s.Service
}

// assemble joins the newest samples with the runtime state of each service.
func (m *Manager) assemble(items []service.Service, cores int) []ServiceUsage {
	users := map[string]int{}
	for _, s := range items {
		users[s.Resource()]++
	}
	list := make([]ServiceUsage, 0, len(items))
	for _, s := range items {
		r := m.services.Status(s)
		u := ServiceUsage{Service: s.ID, Workspace: s.WorkspaceID, Name: s.Name, Mode: s.Mode, State: r.State, Execution: r.Execution, Resource: s.Resource(), Shared: s.Docker != nil && users[s.Resource()] > 1, Uptime: r.Uptime, Status: "stopped"}
		var sampled *measure
		m.mu.RLock()
		settings := m.settings
		if s.Docker != nil {
			sampled = m.containers[s.Resource()]
		} else {
			sampled = m.usage[s.ID]
			if n, ok := m.restarts[s.ID]; ok {
				u.Restarts = &n
			}
		}
		high := slices.ContainsFunc(m.warnings, func(w Warning) bool { return w.Service == s.ID })
		m.mu.RUnlock()
		u.High = high
		if r.Container != nil && r.Container.State != "unknown" && r.Container.State != "missing" && r.Container.State != "unavailable" {
			u.Restarts = &r.Container.RestartCount
		}
		limit := 4 * every(max(settings.Native, settings.Docker, 2))
		switch {
		case !settings.Enabled:
			u.Status, u.Reason = "unavailable", "Resource monitoring is disabled"
		case sampled != nil && sampled.execution == r.Execution && r.Active() && time.Since(sampled.at) < limit:
			at := sampled.at.UTC()
			u.Usage, u.Sampled, u.Status = sampled.Usage, &at, "measured"
			if s.Docker != nil {
				u.HostCPU = scale(u.CPU, float64(cores))
			}
			if sampled.problem != "" {
				u.Status, u.Reason = "unavailable", sampled.problem
			} else if sampled.pending {
				u.Status, u.Reason = "pending", "Rates need a second sample"
			}
		case r.Active():
			u.Status, u.Reason = "pending", "Waiting for the first sample"
		case s.Mode == "remote":
			u.Status, u.Reason = "unsupported", "Remote services run on another system"
		case s.Mode == "external":
			u.Status, u.Reason = "unsupported", "StackPilot did not start this process and cannot verify its identity"
		case s.Docker != nil && (r.State == "unavailable" || r.State == "missing" || r.State == "unknown"):
			u.Status, u.Reason = "unsupported", "The container cannot be inspected"
		}
		list = append(list, u)
	}
	return list
}

func mib(v *uint64) *float64 {
	if v == nil {
		return nil
	}
	return ptr(float64(*v) / (1 << 20))
}

func (m *Manager) warn(now time.Time, host Host, list []ServiceUsage, names map[string]string, totals map[string]Totals, growth map[string]*float64) {
	observations := []observation{}
	seen := map[string]bool{}
	for _, s := range list {
		if s.Status != "measured" && s.Status != "pending" && s.Status != "unavailable" || seen[s.Resource+s.Workspace] {
			continue
		}
		seen[s.Resource+s.Workspace] = true
		base := observation{subject: s.Service, name: s.Name, workspace: s.Workspace, service: s.Service, execution: s.Execution}
		for rule, value := range map[string]*float64{"service_cpu": s.CPU, "service_memory": mib(s.Memory), "service_memory_growth": scale(growth[s.Service], 1<<20)} {
			o := base
			o.rule, o.value = rule, value
			observations = append(observations, o)
		}
	}
	for id, t := range totals {
		if t.Services > 0 {
			observations = append(observations, observation{rule: "workspace_memory", subject: id, name: names[id], workspace: id, value: mib(t.Memory)})
		}
	}
	available := observation{rule: "host_available_memory", subject: "host", name: "this computer"}
	if host.Memory != nil {
		available.value = mib(&host.Memory.Available)
	}
	observations = append(observations, available)
	for _, d := range host.Disks {
		observations = append(observations, observation{rule: "disk_available", subject: d.Path, name: d.Path, value: ptr(100 - d.Percent)})
	}
	changes := m.alerts.evaluate(now, m.Settings(), observations)
	active := m.alerts.list()
	m.mu.Lock()
	m.warnings = active
	if !m.settings.Enabled {
		m.warnings = []Warning{}
	}
	m.mu.Unlock()
	for _, c := range changes {
		id := events.Identity{Workspace: c.warning.Workspace, Service: c.warning.Service}
		if c.resolved == "" {
			m.hub.Publish(id, "monitoring.threshold.triggered", c.warning, 1024)
		} else {
			m.hub.Publish(id, "monitoring.threshold.resolved", map[string]any{"id": c.warning.ID, "rule": c.warning.Rule, "subject": c.warning.Subject, "reason": c.resolved}, 512)
		}
	}
}

// Workspace is one batched update of all services.
type Workspace struct {
	ID       string         `json:"workspace_id"`
	Name     string         `json:"name"`
	Totals   Totals         `json:"totals"`
	Services []ServiceUsage `json:"services"`
	Warnings []Warning      `json:"warnings"`
}

func (m *Manager) publish(host Host, groups map[string][]ServiceUsage, names map[string]string, totals map[string]Totals) {
	if m.hub.Wanted(events.Identity{}, "monitoring.host.updated") {
		m.hub.Publish(events.Identity{}, "monitoring.host.updated", host, 4096)
	}
	for id, list := range groups {
		who := events.Identity{Workspace: id}
		if len(list) > 0 && m.hub.Wanted(who, "monitoring.workspace.updated") {
			m.hub.Publish(who, "monitoring.workspace.updated", Workspace{id, names[id], totals[id], list, m.active(id)}, 512+900*len(list))
		}
	}
}

func (m *Manager) active(workspace string) []Warning {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.DeleteFunc(slices.Clone(m.warnings), func(w Warning) bool { return workspace != "" && w.Workspace != "" && w.Workspace != workspace })
}

func (m *Manager) Host() Host {
	m.mu.RLock()
	defer m.mu.RUnlock()
	h := m.hostNow
	if h.Disks == nil {
		h.Disks = []Disk{}
	}
	return h
}

// Overview covers every workspace. All counts a shared container once.
type Overview struct {
	Host       Host               `json:"host"`
	All        Totals             `json:"totals"`
	Workspaces []Workspace        `json:"workspaces"`
	Warnings   []Warning          `json:"warnings"`
	Timings    map[string]float64 `json:"collection_ms"`
	Series     int                `json:"history_series"`
	Bytes      int                `json:"history_bytes"`
}

func (m *Manager) Overview(ctx context.Context, only string) (Overview, error) {
	items, names, err := m.catalog.Services(ctx)
	if err != nil {
		return Overview{}, err
	}
	if only != "" {
		if _, ok := names[only]; !ok {
			return Overview{}, service.ErrWorkspace
		}
	}
	host := m.Host()
	list := m.assemble(items, cores(host))
	o := Overview{Host: host, All: aggregate(list, cores(host)), Workspaces: []Workspace{}, Warnings: m.active(only), Timings: map[string]float64{}}
	groups := map[string][]ServiceUsage{}
	for _, s := range list {
		groups[s.Workspace] = append(groups[s.Workspace], s)
	}
	m.mu.RLock()
	for k, v := range m.timings {
		o.Timings[k] = v
	}
	previous := m.totals
	m.mu.RUnlock()
	for id, name := range names {
		if only != "" && id != only {
			continue
		}
		t := aggregate(groups[id], cores(host))
		t.Growth, t.TopGrowth = previous[id].Growth, previous[id].TopGrowth
		w := Workspace{id, name, t, groups[id], m.active(id)}
		if w.Services == nil {
			w.Services = []ServiceUsage{}
		}
		o.Workspaces = append(o.Workspaces, w)
	}
	slices.SortFunc(o.Workspaces, func(a, b Workspace) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
	m.history.mu.Lock()
	o.Series = len(m.history.series)
	for _, s := range m.history.series {
		o.Bytes += s.size()
	}
	m.history.mu.Unlock()
	return o, nil
}

func (m *Manager) find(ctx context.Context, id string) (service.Service, ServiceUsage, error) {
	items, _, err := m.catalog.Services(ctx)
	if err != nil {
		return service.Service{}, ServiceUsage{}, err
	}
	for i, u := range m.assemble(items, cores(m.Host())) {
		if u.Service == id {
			return items[i], u, nil
		}
	}
	return service.Service{}, ServiceUsage{}, service.ErrMissing
}

// Peak summarizes the retained history of one series.
type Peak struct {
	CPUPeak       *float64 `json:"cpu_peak"`
	CPUAverage    *float64 `json:"cpu_average"`
	MemoryPeak    *float64 `json:"memory_peak"`
	MemoryAverage *float64 `json:"memory_average"`
}

func (h *history) peak(key string) Peak {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.series[key]
	if s == nil {
		return Peak{}
	}
	all := newBucket(0, 0)
	s.old.each(func(b bucket) {
		if b.generation == s.generation {
			all.merge(b)
		}
	})
	read := func(i int) (*float64, *float64) {
		if all.count[i] == 0 || math.IsNaN(all.high[i]) {
			return nil, nil
		}
		return ptr(round(all.high[i])), ptr(round(all.sum[i] / float64(all.count[i])))
	}
	var p Peak
	p.CPUPeak, p.CPUAverage = read(cpu)
	p.MemoryPeak, p.MemoryAverage = read(memory)
	return p
}

// Processes is the last sample of a managed group.
type Processes struct {
	Service   string     `json:"service_id"`
	Execution string     `json:"execution_id,omitempty"`
	Status    string     `json:"measurement"`
	Reason    string     `json:"reason,omitempty"`
	Sampled   *time.Time `json:"sampled_at"`
	Processes []Member   `json:"processes"`
}

func (m *Manager) Processes(ctx context.Context, id string) (Processes, error) {
	s, u, err := m.find(ctx, id)
	if err != nil {
		return Processes{}, err
	}
	p := Processes{Service: id, Execution: u.Execution, Status: u.Status, Reason: u.Reason, Sampled: u.Sampled, Processes: []Member{}}
	if s.Docker != nil {
		p.Status, p.Reason = "unsupported", "Docker reports only a process count for containers"
		return p, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if sampled := m.usage[id]; sampled != nil && u.Sampled != nil && sampled.members != nil {
		p.Processes = sampled.members
	}
	return p, nil
}
