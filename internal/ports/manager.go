package ports

import (
	"cmp"
	"context"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"stackpilot/internal/events"
	"stackpilot/internal/monitoring"
	"stackpilot/internal/procfs"
	"stackpilot/internal/service"
)

type Summary struct {
	Listeners int `json:"active_listeners"`
	Published int `json:"published_docker_ports"`
	Conflicts int `json:"conflicts"`
	Unmanaged int `json:"unmanaged_listeners"`
	Missing   int `json:"missing_listeners"`
}

// Report is the reusable contract for the Ports page and the future graph.
type Report struct {
	Checked   *time.Time `json:"checked_at"`
	Error     string     `json:"error,omitempty"`
	Summary   Summary    `json:"summary"`
	Listeners []Listener `json:"listeners"`
	Endpoints []Endpoint `json:"endpoints"`
	Conflicts []Conflict `json:"conflicts"`
}

type Manager struct {
	services *service.Manager
	catalog  *service.Catalog
	hub      *events.Hub
	log      *slog.Logger
	proc     procfs.FS

	// refreshing serializes inspections and protects the ownership cache.
	refreshing sync.Mutex
	owners     map[uint64][]owner
	groups     string // live executions at the last ownership scan
	scanned    time.Time
	known      map[string]Conflict
	signature  string

	mu     sync.RWMutex
	report Report
}

type owner struct {
	Owner
	service string
}

func New(services *service.Manager, catalog *service.Catalog, logger *slog.Logger) *Manager {
	return &Manager{services: services, catalog: catalog, hub: services.Logs().Hub, log: logger, proc: procfs.Host, owners: map[uint64][]owner{}, known: map[string]Conflict{}, report: empty()}
}

func empty() Report {
	return Report{Listeners: []Listener{}, Endpoints: []Endpoint{}, Conflicts: []Conflict{}}
}

const ownershipAge = 30 * time.Second

// resolve maps socket inodes to processes. Reading all descriptors is the
// expensive part, so it runs only when a new socket or execution appears.
func (m *Manager) resolve(sockets []Socket, fresh bool) {
	live := m.services.Live()
	keys := make([]string, 0, len(live))
	for _, l := range live {
		keys = append(keys, l.Execution)
	}
	slices.Sort(keys)
	groups := strings.Join(keys, " ")
	unseen := slices.ContainsFunc(sockets, func(s Socket) bool { _, ok := m.owners[s.Inode]; return !ok })
	if !fresh && !unseen && groups == m.groups && time.Since(m.scanned) < ownershipAge {
		return
	}
	owners := map[uint64][]owner{}
	for _, s := range sockets {
		owners[s.Inode] = nil // seen, even if no owner is visible
	}
	list, err := m.proc.Scan()
	if err == nil {
		managed := monitoring.Assign(list, live)
		for _, p := range list {
			inodes, err := m.proc.Sockets(p.PID)
			if err != nil {
				continue // another user's process or already gone
			}
			for _, inode := range inodes {
				if _, ok := owners[inode]; ok {
					o := owner{Owner{p.PID, m.proc.Title(p)}, managed[p.PID]}
					if !slices.Contains(owners[inode], o) {
						owners[inode] = append(owners[inode], o)
					}
				}
			}
		}
	}
	m.owners, m.groups, m.scanned = owners, groups, time.Now()
}

func identify(transport string, ip netip.Addr, port int) string {
	return transport + "/" + net.JoinHostPort(ip.String(), strconv.Itoa(port))
}

// inspect reads the current sockets and names their owners.
func (m *Manager) inspect(items []service.Service, names map[string]string, fresh bool) ([]Listener, error) {
	sockets, err := Sockets(m.proc)
	if err != nil {
		return nil, err
	}
	m.resolve(sockets, fresh)
	index := map[string]service.Service{}
	for _, s := range items {
		index[s.ID] = s
	}
	byID := map[string]*Listener{}
	order := []string{}
	add := func(l Listener) *Listener {
		if old := byID[l.ID]; old != nil {
			return old
		}
		byID[l.ID] = &l
		order = append(order, l.ID)
		return &l
	}
	self := os.Getpid()
	for _, s := range sockets {
		state := "listening"
		if s.Transport == "udp" {
			state = "bound"
		}
		// Several sockets can share a binding through SO_REUSEPORT.
		l := add(Listener{ID: identify(s.Transport, s.Address, s.Port), Transport: s.Transport, Family: s.Family, Address: s.Address.String(), Port: s.Port, State: state, Ownership: "unknown", Owners: []Owner{}, Services: []Associate{}, Source: "unmanaged", ip: s.Address})
		if len(m.owners[s.Inode]) == 0 && l.Ownership != "visible" && s.User != os.Getuid() {
			l.Ownership = "restricted"
		}
		for _, o := range m.owners[s.Inode] {
			l.Ownership = "visible"
			if !slices.Contains(l.Owners, o.Owner) {
				l.Owners = append(l.Owners, o.Owner)
			}
			if o.PID == self {
				l.Source = "stackpilot"
			}
			if s, ok := index[o.service]; ok && !l.holds(s.ID) {
				l.Source = "managed"
				l.Services = append(l.Services, associate(s, names))
			}
		}
	}
	for _, s := range items {
		if s.Docker == nil {
			continue
		}
		r := m.services.Status(s)
		if r.State != "running" || r.Container == nil {
			continue
		}
		for _, p := range r.Container.Ports {
			ip, err := netip.ParseAddr(p.HostIP)
			if err != nil {
				ip = netip.IPv4Unspecified()
			}
			if p.HostPort == 0 || p.Dynamic || p.Protocol != "tcp" && p.Protocol != "udp" {
				continue
			}
			family := "ipv4"
			if ip.Is6() {
				family = "ipv6"
			}
			l := add(Listener{ID: identify(p.Protocol, ip, p.HostPort), Transport: p.Protocol, Family: family, Address: ip.String(), Port: p.HostPort, State: "published", Ownership: "unknown", Owners: []Owner{}, Services: []Associate{}, ip: ip})
			l.Source, l.Container = "docker", &Container{r.Container.ID, r.Container.Name, p.Container}
			if !l.holds(s.ID) {
				l.Services = append(l.Services, associate(s, names))
			}
		}
	}
	list := make([]Listener, 0, len(order))
	for _, id := range order {
		list = append(list, *byID[id])
	}
	slices.SortFunc(list, func(a, b Listener) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Transport, b.Transport), cmp.Compare(a.Address, b.Address))
	})
	return list, nil
}

func addresses() []netip.Addr {
	list := []netip.Addr{}
	found, _ := net.InterfaceAddrs()
	for _, a := range found {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			list = append(list, p.Addr().Unmap().WithZone(""))
		}
	}
	return list
}

func (m *Manager) input(items []service.Service, names map[string]string, listeners []Listener, leaving map[string]bool) input {
	return input{services: items, names: names, listeners: listeners, local: addresses(), status: m.services.Status, address: m.services.Address, output: m.services.Output, leaving: leaving}
}

func summarize(r *Report) {
	r.Summary = Summary{Conflicts: len(r.Conflicts)}
	for _, l := range r.Listeners {
		if l.State != "published" {
			r.Summary.Listeners++
		}
		if l.Container != nil {
			r.Summary.Published++
		}
		if l.Source == "unmanaged" {
			r.Summary.Unmanaged++
		}
	}
	for _, e := range r.Endpoints {
		if e.Status == "missing_listener" {
			r.Summary.Missing++
		}
	}
}

// Collect is one interval of the port loop.
func (m *Manager) Collect(ctx context.Context) { _ = m.Refresh(ctx, false) }

// Refresh inspects the host. Fresh also reads all socket owners again.
func (m *Manager) Refresh(ctx context.Context, fresh bool) error {
	m.refreshing.Lock()
	defer m.refreshing.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	items, names, err := m.catalog.Services(ctx)
	if err != nil {
		return err
	}
	listeners, err := m.inspect(items, names, fresh)
	if err != nil {
		m.mu.Lock()
		m.report.Error = "Local sockets could not be read. The last result is shown"
		m.mu.Unlock()
		return err
	}
	now := time.Now().UTC()
	r := Report{Checked: &now, Listeners: listeners}
	r.Endpoints, r.Conflicts = assess(m.input(items, names, listeners, nil))
	summarize(&r)
	m.mu.Lock()
	m.report = r
	m.mu.Unlock()
	m.announce(r)
	return nil
}

// announce publishes differences only. Listener details stay on HTTP.
func (m *Manager) announce(r Report) {
	next := map[string]Conflict{}
	for _, c := range r.Conflicts {
		next[c.ID] = c
		if _, ok := m.known[c.ID]; !ok {
			m.hub.Publish(events.Identity{Workspace: c.Workspace, Service: c.Service}, "port.conflict.detected", c, 1024)
		}
	}
	for id, c := range m.known {
		if _, ok := next[id]; !ok {
			m.hub.Publish(events.Identity{Workspace: c.Workspace, Service: c.Service}, "port.conflict.resolved", map[string]any{"id": id, "port": c.Port, "service_name": c.ServiceName}, 512)
		}
	}
	m.known = next
	var b strings.Builder
	for _, l := range r.Listeners {
		b.WriteString(l.ID + l.State + l.Source)
		for _, o := range l.Owners {
			b.WriteString(" " + strconv.Itoa(o.PID))
		}
	}
	for _, e := range r.Endpoints {
		b.WriteString(e.ID + e.Status)
	}
	if signature := b.String(); signature != m.signature {
		m.signature = signature
		m.hub.Publish(events.Identity{}, "ports.changed", r.Summary, 256)
	}
}

func (m *Manager) Report() Report {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.report
}

// Select narrows a report to one workspace or service. Unrelated listeners
// stay visible only if they take part in a conflict.
func (r Report) Select(keep func(workspace, service string) bool) Report {
	out := empty()
	out.Checked, out.Error = r.Checked, r.Error
	used := map[string]bool{}
	for _, e := range r.Endpoints {
		if keep(e.Workspace, e.Service) {
			out.Endpoints = append(out.Endpoints, e)
			for _, id := range e.Listeners {
				used[id] = true
			}
		}
	}
	for _, c := range r.Conflicts {
		if keep(c.Workspace, c.Service) || c.Kind == "configuration" && keep(c.Other.Workspace, c.Other.Service) {
			out.Conflicts = append(out.Conflicts, c)
			if ip, err := netip.ParseAddr(c.Other.Address); err == nil && c.Kind != "configuration" {
				used[identify(c.Transport, ip, c.Other.Port)] = true
			}
		}
	}
	for _, l := range r.Listeners {
		if used[l.ID] || slices.ContainsFunc(l.Services, func(a Associate) bool { return keep(a.Workspace, a.Service) }) {
			out.Listeners = append(out.Listeners, l)
		}
	}
	summarize(&out)
	return out
}

// Check compares services that a plan starts with the sockets of this moment.
// It only warns, because the later bind decides.
func (m *Manager) Check(ctx context.Context, starting []service.Service, leaving map[string]bool) map[string][]Conflict {
	result := map[string][]Conflict{}
	if len(starting) == 0 {
		return result
	}
	all, names, err := m.catalog.Services(ctx)
	if err != nil {
		return result
	}
	m.refreshing.Lock()
	listeners, err := m.inspect(all, names, true)
	m.refreshing.Unlock()
	if err != nil {
		return result
	}
	_, conflicts := assess(m.input(starting, names, listeners, leaving))
	for _, c := range conflicts {
		if c.Kind == "bind_failure" {
			c.Kind = "occupied" // The earlier attempt is not news here.
		}
		result[c.Service] = append(result[c.Service], c)
	}
	return result
}
