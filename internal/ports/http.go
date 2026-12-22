package ports

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"

	"github.com/go-chi/chi/v5"

	"stackpilot/internal/httpapi"
	"stackpilot/internal/service"
)

var errEndpoint = service.Fields{"endpoint_id": "Choose an endpoint of this local service"}

func (m *Manager) reply(w http.ResponseWriter, value any, err error) {
	var fields service.Fields
	var used service.InUse
	switch {
	case err == nil:
		httpapi.JSON(w, 200, value)
	case errors.As(err, &fields):
		httpapi.Error(w, 422, "port_validation_failed", "Check the port request", fields)
	case errors.As(err, &used):
		httpapi.Error(w, 409, "port_conflict", err.Error(), nil)
	case errors.Is(err, service.ErrMissing):
		httpapi.Error(w, 404, "service_not_found", err.Error(), nil)
	case errors.Is(err, service.ErrWorkspace):
		httpapi.Error(w, 404, "workspace_not_found", err.Error(), nil)
	default:
		m.log.Error("port request failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
		httpapi.Error(w, 500, "internal_error", "Unable to inspect local ports", nil)
	}
}

type suggestion struct {
	Requested    int   `json:"requested_port"`
	Alternatives []int `json:"alternatives"`
	service.PortImpact
	Note string `json:"note"`
}

const (
	candidates   = 200
	alternatives = 3
)

// free tries a real bind and releases it at once. It does not change the
// port of any application.
func free(host []netip.Addr, via string, port int) bool {
	if len(host) == 0 {
		host = []netip.Addr{netip.IPv4Unspecified()}
	}
	for i, a := range host {
		address := net.JoinHostPort(a.String(), strconv.Itoa(port))
		var err error
		if via == "udp" {
			var c net.PacketConn
			if c, err = net.ListenPacket("udp", address); err == nil {
				c.Close()
			}
		} else {
			var l net.Listener
			if l, err = net.Listen("tcp", address); err == nil {
				l.Close()
			}
		}
		if err != nil && (i == 0 || !a.Is6()) { // IPv6 can be disabled
			return false
		}
	}
	return true
}

// taken lists ports that a socket holds or that any service has configured.
func taken(r Report, via string, host []netip.Addr) map[int]bool {
	list := map[int]bool{}
	for _, l := range r.Listeners {
		if same, _ := match(host, l.ip); same && l.Transport == via {
			list[l.Port] = true
		}
	}
	for _, e := range r.Endpoints {
		if e.Via == via {
			list[e.Port] = true
		}
	}
	return list
}

func (m *Manager) target(ctx context.Context, id, endpoint string) (service.Service, service.Endpoint, error) {
	items, _, err := m.catalog.Services(ctx)
	if err != nil {
		return service.Service{}, service.Endpoint{}, err
	}
	i := slices.IndexFunc(items, func(s service.Service) bool { return s.ID == id })
	if i < 0 {
		return service.Service{}, service.Endpoint{}, service.ErrMissing
	}
	s := items[i]
	at := slices.IndexFunc(s.Endpoints, func(e service.Endpoint) bool { return e.ID == endpoint })
	if s.Mode != "local" || s.Docker != nil || at < 0 {
		return service.Service{}, service.Endpoint{}, errEndpoint
	}
	return s, s.Endpoints[at], nil
}

func (m *Manager) suggest(ctx context.Context, id, endpoint string) (suggestion, error) {
	s, ep, err := m.target(ctx, id, endpoint)
	if err != nil {
		return suggestion{}, err
	}
	if err = m.Refresh(ctx, false); err != nil {
		return suggestion{}, err
	}
	result := suggestion{Requested: ep.Port, Alternatives: []int{}, Note: "Free at this moment. Another application can still take the port before the start"}
	if result.PortImpact, err = m.services.PortImpact(ctx, s, ep); err != nil {
		return suggestion{}, err
	}
	host, via := hosts(ep.Host), transport(ep.Protocol)
	used := taken(m.Report(), via, host)
	for port := ep.Port + 1; port <= min(65535, ep.Port+candidates) && len(result.Alternatives) < alternatives; port++ {
		if !used[port] && free(host, via, port) {
			result.Alternatives = append(result.Alternatives, port)
		}
	}
	return result, nil
}

func (m *Manager) move(ctx context.Context, id, endpoint string, port int) (any, error) {
	s, ep, err := m.target(ctx, id, endpoint)
	if err != nil {
		return nil, err
	}
	if port < 1 || port > 65535 || port == ep.Port {
		return nil, service.Fields{"port": "Choose another port between 1 and 65535"}
	}
	impact, err := m.services.PortImpact(ctx, s, ep)
	if err != nil {
		return nil, err
	}
	if impact.Profile != "" {
		return nil, service.InUse("The applied profile " + impact.Profile + " sets this port. Edit the profile instead")
	}
	if err = m.Refresh(ctx, false); err != nil {
		return nil, err
	}
	if !free(hosts(ep.Host), transport(ep.Protocol), port) {
		return nil, service.InUse(fmt.Sprintf("Port %d is in use now. Ask for new suggestions", port))
	}
	updated, err := m.services.MovePort(ctx, s, endpoint, port)
	if err != nil {
		return nil, err
	}
	_ = m.Refresh(ctx, false)
	return struct {
		Service service.Service    `json:"service"`
		Impact  service.PortImpact `json:"impact"`
	}{updated, impact}, nil
}

func (m *Manager) Register(r chi.Router) {
	exists := func(ctx context.Context, workspace, id string) error {
		items, names, err := m.catalog.Services(ctx)
		if err != nil {
			return err
		}
		if _, ok := names[workspace]; workspace != "" && !ok {
			return service.ErrWorkspace
		}
		if id != "" && !slices.ContainsFunc(items, func(s service.Service) bool { return s.ID == id }) {
			return service.ErrMissing
		}
		return nil
	}
	current := func(ctx context.Context) (Report, error) {
		if m.Report().Checked == nil {
			// Before the first interval, or while monitoring is disabled.
			if err := m.Refresh(ctx, false); err != nil {
				return Report{}, err
			}
		}
		return m.Report(), nil
	}
	r.Get("/api/v1/ports", func(w http.ResponseWriter, r *http.Request) {
		report, err := current(r.Context())
		m.reply(w, report, err)
	})
	r.Post("/api/v1/ports/refresh", func(w http.ResponseWriter, r *http.Request) {
		err := m.Refresh(r.Context(), true)
		m.reply(w, m.Report(), err)
	})
	const ws, item = "/api/v1/workspaces/{id}/ports", "/api/v1/services/{id}/ports"
	narrowed := func(workspace bool, pick func(Report) any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			id := chi.URLParam(r, "id")
			var err error
			if workspace {
				err = exists(r.Context(), id, "")
			} else {
				err = exists(r.Context(), "", id)
			}
			var report Report
			if err == nil {
				report, err = current(r.Context())
			}
			report = report.Select(func(w, s string) bool { return workspace && w == id || !workspace && s == id })
			m.reply(w, pick(report), err)
		}
	}
	whole := func(r Report) any { return r }
	r.Get(ws, narrowed(true, whole))
	r.Get(ws+"/conflicts", narrowed(true, func(r Report) any { return r.Conflicts }))
	r.Get(item, narrowed(false, whole))
	r.Post(item+"/suggest", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Endpoint string `json:"endpoint_id"`
		}
		if httpapi.Decode(w, r, &in) {
			result, err := m.suggest(r.Context(), chi.URLParam(r, "id"), in.Endpoint)
			m.reply(w, result, err)
		}
	})
	r.Post(item+"/apply", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Endpoint string `json:"endpoint_id"`
			Port     int    `json:"port"`
		}
		if httpapi.Decode(w, r, &in) {
			result, err := m.move(r.Context(), chi.URLParam(r, "id"), in.Endpoint, in.Port)
			m.reply(w, result, err)
		}
	})
}
