package docker

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"

	"stackpilot/internal/process"
)

const maxContainers = 500

type Endpoint struct {
	Name      string `json:"name"`
	Protocol  string `json:"protocol"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Container string `json:"container_port"`
	Primary   bool   `json:"is_primary"`
}

// Suggestion is a starting point. The user can change every value.
type Suggestion struct {
	Name      string     `json:"name"`
	Category  string     `json:"category"`
	Endpoints []Endpoint `json:"endpoints"`
}

var known = []struct{ match, name, category string }{
	{"postgres postgis timescaledb pgvector", "PostgreSQL", "database"},
	{"valkey", "Valkey", "cache"},
	{"redis", "Redis", "cache"},
	{"memcached", "Memcached", "cache"},
	{"rabbitmq", "RabbitMQ", "message_broker"},
	{"kafka redpanda", "Kafka", "message_broker"},
	{"nats", "NATS", "message_broker"},
	{"minio", "MinIO", "infrastructure"},
	{"mongo mongodb", "MongoDB", "database"},
	{"mysql mariadb", "MySQL", "database"},
	{"elasticsearch opensearch", "Elasticsearch", "database"},
	{"nginx traefik caddy haproxy", "Gateway", "gateway"},
}

var wellKnown = map[string]struct{ name, protocol, category string }{
	"5432/tcp":  {"PostgreSQL", "postgresql", "database"},
	"6379/tcp":  {"RESP", "redis", "cache"},
	"5672/tcp":  {"AMQP", "amqp", "message_broker"},
	"5671/tcp":  {"AMQPS", "amqps", "message_broker"},
	"15672/tcp": {"Management", "http", ""},
	"9092/tcp":  {"Kafka", "kafka", "message_broker"},
	"27017/tcp": {"MongoDB", "tcp", "database"},
	"3306/tcp":  {"MySQL", "tcp", "database"},
	"9200/tcp":  {"HTTP", "http", "database"},
	"80/tcp":    {"HTTP", "http", ""},
	"3000/tcp":  {"HTTP", "http", ""},
	"8000/tcp":  {"HTTP", "http", ""},
	"8080/tcp":  {"HTTP", "http", ""},
	"443/tcp":   {"HTTPS", "https", ""},
	"8443/tcp":  {"HTTPS", "https", ""},
}

func repository(image string) string {
	image, _, _ = strings.Cut(image, "@")
	base := path.Base(image)
	base, _, _ = strings.Cut(base, ":")
	return strings.ToLower(base)
}

// suggest combines the image name, Compose service and container ports, so
// private images still get useful protocols.
func suggest(c Info) Suggestion {
	s := Suggestion{Name: c.Name, Category: "custom", Endpoints: []Endpoint{}}
	words := strings.FieldsFunc(repository(c.Image)+" "+strings.ToLower(c.Compose), func(r rune) bool { return strings.ContainsRune(" -_.", r) })
	minio := false
search:
	for _, k := range known {
		for _, word := range strings.Fields(k.match) {
			if slices.Contains(words, word) {
				s.Name, s.Category = k.name, k.category
				minio = word == "minio"
				break search
			}
		}
	}
	names := map[string]bool{}
	for _, p := range c.Ports {
		if s.Category == "custom" && wellKnown[p.Container].category != "" {
			s.Category = wellKnown[p.Container].category
		}
		if p.HostPort == 0 || p.Protocol != "tcp" && p.Protocol != "udp" {
			continue
		}
		e := Endpoint{Name: "Port " + p.Container, Protocol: p.Protocol, Host: p.Address, Port: p.HostPort, Container: p.Container, Primary: len(s.Endpoints) == 0}
		if w, ok := wellKnown[p.Container]; ok {
			e.Name, e.Protocol = w.name, w.protocol
		} else if minio && p.Protocol == "tcp" {
			e.Protocol = "http"
			e.Name = map[string]string{"9000/tcp": "S3 API", "9001/tcp": "Console"}[p.Container]
			if e.Name == "" {
				e.Name = "Port " + p.Container
			}
		}
		// IPv4 and IPv6 wildcards describe the same local endpoint.
		if slices.ContainsFunc(s.Endpoints, func(o Endpoint) bool { return o.Container == e.Container && o.Port == e.Port }) {
			continue
		}
		for n, base := 2, e.Name; names[e.Name]; n++ {
			e.Name = base + " " + strconv.Itoa(n)
		}
		names[e.Name] = true
		s.Endpoints = append(s.Endpoints, e)
	}
	return s
}

// List inspects running and stopped containers without changing them.
func (m *Manager) List(ctx context.Context) ([]Info, error) {
	api, engine, err := m.client(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*callTimeout)
	defer cancel()
	list, err := api.ContainerList(ctx, client.ContainerListOptions{All: true, Limit: maxContainers})
	if err != nil {
		return nil, m.failed(api, err, "list")
	}
	items := make([]Info, len(list.Items))
	errs := make([]error, len(items))
	limit := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, c := range list.Items {
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }()
			items[i], errs[i] = inspect(ctx, api, engine, c.ID)
		})
	}
	wg.Wait()
	result := make([]Info, 0, len(items))
	for i := range items {
		// A container may disappear between listing and inspection.
		if errs[i] == nil {
			result = append(result, items[i])
		} else if !errdefs.IsNotFound(errs[i]) {
			return nil, m.failed(api, errs[i], "list")
		}
	}
	slices.SortStableFunc(result, func(a, b Info) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}

func (m *Manager) Inspect(ctx context.Context, id string) (Info, error) {
	api, engine, err := m.client(ctx)
	if err != nil {
		return Info{}, err
	}
	c, err := inspect(ctx, api, engine, id)
	if errdefs.IsNotFound(err) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, m.failed(api, err, "inspect")
	}
	return c, nil
}

// Address resolves a container port against the live host mapping. The saved
// address remains in use until a running container reports its bindings.
func (m *Manager) Address(t Target, port, host string, saved int) (string, int, bool) {
	if m == nil || port == "" {
		return host, saved, true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.entries[t.Key()]
	if e == nil || e.info == nil || !e.info.live() || !m.available.ok() {
		return host, saved, true
	}
	var found *process.Port
	for i, p := range e.info.Ports {
		if p.Container != port || p.HostPort == 0 {
			continue
		}
		if p.HostPort == saved && p.Address == host {
			return host, saved, true
		}
		if found == nil {
			found = &e.info.Ports[i]
		}
	}
	if found == nil {
		return host, saved, false
	}
	return found.Address, found.HostPort, true
}
