package ports

import (
	"cmp"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"stackpilot/internal/process"
	"stackpilot/internal/service"
)

type Owner struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

type Associate struct {
	Service       string `json:"service_id"`
	Name          string `json:"service_name"`
	Workspace     string `json:"workspace_id"`
	WorkspaceName string `json:"workspace_name"`
}

type Container struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Port string `json:"container_port"`
}

// Listener is one observed binding. Published ports can exist without a host
// socket when Docker forwards them in the kernel.
type Listener struct {
	ID        string `json:"id"`
	Transport string `json:"transport"`
	Family    string `json:"family"`
	Address   string `json:"address"`
	Port      int    `json:"port"`
	// State is listening for TCP, bound for UDP or published.
	State string `json:"state"`
	// Ownership is visible, restricted for another user's process, or unknown.
	Ownership string      `json:"ownership"`
	Owners    []Owner     `json:"owners"`
	Services  []Associate `json:"services"`
	Container *Container  `json:"container"`
	// Source is managed, docker, stackpilot or unmanaged.
	Source string `json:"source"`

	ip netip.Addr
}

// Other names the side of a conflict that already holds a binding.
type Other struct {
	Process       string `json:"process,omitempty"`
	PID           int    `json:"pid,omitempty"`
	Address       string `json:"address"`
	Port          int    `json:"port"`
	Ownership     string `json:"ownership"`
	Container     string `json:"container,omitempty"`
	Service       string `json:"service_id,omitempty"`
	ServiceName   string `json:"service_name,omitempty"`
	Workspace     string `json:"workspace_id,omitempty"`
	WorkspaceName string `json:"workspace_name,omitempty"`
}

type Conflict struct {
	ID string `json:"id"`
	// Kind is occupied, configuration or bind_failure.
	Kind         string `json:"kind"`
	Workspace    string `json:"workspace_id"`
	Service      string `json:"service_id"`
	ServiceName  string `json:"service_name"`
	Endpoint     string `json:"endpoint_id"`
	EndpointName string `json:"endpoint_name"`
	Transport    string `json:"transport"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	// Certain is false when socket options or name resolution decide.
	Certain bool   `json:"certain"`
	Message string `json:"message"`
	Other   Other  `json:"other"`
}

// Endpoint compares one configured endpoint with observed bindings.
type Endpoint struct {
	Associate
	Mode     string `json:"execution_mode"`
	ID       string `json:"endpoint_id"`
	Name     string `json:"endpoint_name"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Via      string `json:"transport"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	// Listeners are the bindings that serve this endpoint.
	Listeners []string `json:"listener_ids"`
	Actual    string   `json:"actual_address,omitempty"`
	Conflicts []string `json:"conflict_ids"`
}

type input struct {
	services  []service.Service
	names     map[string]string // workspace names
	listeners []Listener
	local     []netip.Addr
	status    func(service.Service) process.Status
	address   func(service.Service, service.Endpoint) (service.Endpoint, bool)
	output    func(service.Service) string
	// leaving marks services that a plan stops before others start.
	leaving map[string]bool
}

var refused = regexp.MustCompile(`(?i)address already in use|EADDRINUSE|port[^\n]{0,20} is already (in use|allocated)`)

func associate(s service.Service, names map[string]string) Associate {
	return Associate{s.ID, s.Name, s.WorkspaceID, names[s.WorkspaceID]}
}

func (l Listener) holds(id string) bool {
	return slices.ContainsFunc(l.Services, func(a Associate) bool { return a.Service == id })
}

func (l Listener) describe() Other {
	o := Other{Address: l.Address, Port: l.Port, Ownership: l.Ownership}
	if len(l.Owners) > 0 {
		o.Process, o.PID = l.Owners[0].Name, l.Owners[0].PID
	}
	if l.Container != nil {
		o.Container = l.Container.Name
	}
	if len(l.Services) > 0 {
		a := l.Services[0]
		o.Service, o.ServiceName, o.Workspace, o.WorkspaceName = a.Service, a.Name, a.Workspace, a.WorkspaceName
	}
	return o
}

func (o Other) String() string {
	switch {
	case o.ServiceName != "":
		return o.ServiceName + " in " + o.WorkspaceName
	case o.Container != "":
		return "the container " + o.Container
	case o.Process != "":
		return fmt.Sprintf("%s (PID %d)", o.Process, o.PID)
	case o.Ownership == "restricted":
		return "a process of another user"
	}
	return "an unknown process"
}

type binding struct {
	s     service.Service
	index int // in the endpoint result
	hosts []netip.Addr
}

// assess has no side effects. Remote services never appear, because their
// endpoints do not use local ports.
func assess(in input) ([]Endpoint, []Conflict) {
	endpoints, conflicts := []Endpoint{}, []Conflict{}
	starting := map[string][]binding{} // idle bindings by workspace, transport and port
	for _, s := range in.services {
		if s.Mode == "remote" {
			continue
		}
		r := in.status(s)
		for _, saved := range s.Endpoints {
			ep, published := in.address(s, saved)
			host := hosts(ep.Host)
			if !onHost(host, in.local) {
				continue
			}
			e := Endpoint{Associate: associate(s, in.names), Mode: s.Mode, ID: ep.ID, Name: ep.Name, Protocol: ep.Protocol, Host: ep.Host, Port: ep.Port, Via: transport(ep.Protocol), Listeners: []string{}, Conflicts: []string{}}
			var own, others []Listener
			var elsewhere *Listener
			sure := map[string]bool{}
			for _, l := range in.listeners {
				if l.Port != ep.Port || l.Transport != e.Via {
					continue
				}
				same, certain := match(host, l.ip)
				switch {
				case l.holds(s.ID) && same:
					own = append(own, l)
				case l.holds(s.ID):
					elsewhere = &l
				case same && !slices.ContainsFunc(l.Services, func(a Associate) bool { return in.leaving[a.Service] }):
					others, sure[l.ID] = append(others, l), certain
				}
			}
			if s.Mode == "external" {
				// The process is expected to be someone else's.
				own, others = others, nil
			}
			for _, l := range own {
				e.Listeners = append(e.Listeners, l.ID)
				e.Actual = net.JoinHostPort(l.Address, strconv.Itoa(l.Port))
			}
			running := r.Active() || r.Group != nil
			switch {
			case len(own) > 0:
				e.Status, e.Message = own[0].State, "Listening on "+e.Actual
				if own[0].State == "bound" {
					e.Message = "UDP socket bound to " + e.Actual
				} else if own[0].State == "published" {
					e.Message = "Docker publishes this port on " + e.Actual
				}
				if s.Mode == "external" {
					e.Message += ". Matched by address only, the owner is not verified"
				}
				if len(host) == 1 && !host[0].IsUnspecified() && own[0].ip.IsUnspecified() && s.Docker == nil && s.Mode == "local" {
					e.Message += ". The application accepts connections on all interfaces"
				}
			case elsewhere != nil:
				e.Status = "different_binding"
				e.Actual = net.JoinHostPort(elsewhere.Address, strconv.Itoa(elsewhere.Port))
				e.Listeners = append(e.Listeners, elsewhere.ID)
				e.Message = "The application listens on " + e.Actual + " instead of the configured address"
			case s.Mode == "external":
				e.Status, e.Message = "missing_listener", "No local process listens on this address"
			case s.Docker != nil && !running && (r.State == "unavailable" || r.State == "missing" || r.State == "unknown"):
				e.Status, e.Message = "unknown", "The container cannot be inspected"
			case s.Docker != nil && running && !published:
				e.Status, e.Message = "missing_listener", "The container does not publish this port"
			case running:
				e.Status, e.Message = "missing_listener", "The service is running but does not listen on this port"
			default:
				e.Status, e.Message = "available", "Free at the last check"
			}
			if len(own) == 0 && s.Mode != "external" && e.Status != "unknown" {
				for _, l := range others {
					o := l.describe()
					c := Conflict{ID: strings.Join([]string{"occupied", s.ID, ep.ID, l.ID}, "|"), Kind: "occupied", Workspace: s.WorkspaceID, Service: s.ID, ServiceName: s.Name, Endpoint: ep.ID, EndpointName: ep.Name, Transport: e.Via, Host: ep.Host, Port: ep.Port, Certain: sure[l.ID], Other: o}
					c.Message = fmt.Sprintf("Port %d is already in use by %s on %s", ep.Port, o, net.JoinHostPort(l.Address, strconv.Itoa(l.Port)))
					if !c.Certain {
						c.Message = fmt.Sprintf("Port %d may conflict with %s on %s", ep.Port, o, net.JoinHostPort(l.Address, strconv.Itoa(l.Port)))
					}
					e.Status = "potential_conflict"
					if !running && s.Mode == "local" && (r.State == "failed" || r.State == "exited") && failedToBind(in.output(s), ep.Port, len(s.Endpoints)) {
						c.Kind, e.Status = "bind_failure", "bind_failure"
						c.Message = "The last start could not bind. " + c.Message
					}
					e.Message = c.Message
					conflicts = append(conflicts, c)
					e.Conflicts = append(e.Conflicts, c.ID)
				}
				if len(others) == 0 && !running && s.Mode == "local" && r.State == "failed" && failedToBind(in.output(s), ep.Port, len(s.Endpoints)) {
					e.Message = "Free at the last check. The last start failed because the port was in use"
				}
			}
			endpoints = append(endpoints, e)
			if s.Mode != "external" && s.Enabled && !in.leaving[s.ID] && len(host) > 0 {
				key := s.WorkspaceID + "/" + e.Via + "/" + strconv.Itoa(ep.Port)
				starting[key] = append(starting[key], binding{s, len(endpoints) - 1, host})
			}
		}
	}
	// Two saved services can claim one binding before either runs. An occupied
	// port already explains the problem when one of them is active.
	for _, list := range starting {
		for i, a := range list {
			for _, b := range list[i+1:] {
				first, second := &endpoints[a.index], &endpoints[b.index]
				if a.s.ID == b.s.ID || a.s.Resource() == b.s.Resource() || len(first.Listeners)+len(second.Listeners)+len(first.Conflicts)+len(second.Conflicts) > 0 {
					continue
				}
				overlaps, certain := false, false
				for _, h := range b.hosts {
					if ok, sure := match(a.hosts, h); ok {
						overlaps, certain = true, certain || sure
					}
				}
				if !overlaps {
					continue
				}
				c := Conflict{ID: strings.Join([]string{"configuration", first.ID, second.ID}, "|"), Kind: "configuration", Workspace: a.s.WorkspaceID, Service: a.s.ID, ServiceName: a.s.Name, Endpoint: first.ID, EndpointName: first.Name, Transport: first.Via, Host: first.Host, Port: first.Port, Certain: certain,
					Other: Other{Address: second.Host, Port: second.Port, Ownership: "configured", Service: b.s.ID, ServiceName: b.s.Name, Workspace: b.s.WorkspaceID, WorkspaceName: second.WorkspaceName}}
				c.Message = fmt.Sprintf("%s and %s are both configured for port %d. They cannot run at the same time", a.s.Name, b.s.Name, first.Port)
				conflicts = append(conflicts, c)
				for _, e := range []*Endpoint{first, second} {
					e.Status, e.Message = "potential_conflict", c.Message
				}
				first.Conflicts, second.Conflicts = append(first.Conflicts, c.ID), append(second.Conflicts, c.ID)
			}
		}
	}
	slices.SortFunc(conflicts, func(a, b Conflict) int { return cmp.Compare(a.ID, b.ID) })
	return endpoints, conflicts
}

// failedToBind requires the port in the output unless there is no other one.
func failedToBind(output string, port, endpoints int) bool {
	return refused.MatchString(output) && (endpoints == 1 || regexp.MustCompile(`\b`+strconv.Itoa(port)+`\b`).MatchString(output))
}
