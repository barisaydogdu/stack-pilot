package service

import (
	"context"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"stackpilot/internal/endpoint"
	"stackpilot/internal/environment"
)

// Connection is a link that the environment of a service implies. It names
// variables and never contains their values.
type Connection struct {
	Source string `json:"source_service_id"`
	Target string `json:"target_service_id"`
	// Endpoint is empty when a reference names no existing endpoint.
	Endpoint string `json:"target_endpoint_key"`
	// Kind is "reference" for ${services.…} and "address" for a matching host and port.
	Kind      string   `json:"kind"`
	Variables []string `json:"variables"`
	// Shared means that only workspace or profile variables imply the link.
	// Every local service receives them, whether it uses them or not.
	Shared bool `json:"shared"`
}

// Connections derives links from the effective environment of each service.
// Remote services are skipped, because these settings do not reach them.
func (m *Manager) Connections(ctx context.Context, c Configuration) []Connection {
	result := []Connection{}
	resolver := m.Resolver(c)
	owners := map[string][]Resolved{}
	for _, s := range c.Services {
		list, _ := resolver.All(ctx, s.ID)
		for _, ep := range list {
			key := address(ep.Host, ep.Port)
			owners[key] = append(owners[key], ep)
		}
	}
	for _, saved := range c.Services {
		s := c.Overlay(saved)
		if s.Mode == "remote" {
			continue
		}
		found := map[[2]string]*Connection{}
		add := func(target, key, kind, variable string, shared bool) {
			if target == s.ID || shared && s.Mode != "local" {
				return
			}
			l := found[[2]string{target, key}]
			if l == nil {
				l = &Connection{Source: s.ID, Target: target, Endpoint: key, Kind: kind, Shared: true}
				found[[2]string{target, key}] = l
			}
			if kind == "reference" {
				l.Kind = kind
			}
			l.Shared = l.Shared && shared
			if !slices.Contains(l.Variables, variable) {
				l.Variables = append(l.Variables, variable)
			}
		}
		used := m.Environment(ctx, c, s, Draft{}).Used()
		values := map[string]environment.Used{}
		for _, u := range used {
			values[u.Key] = u
		}
		for _, u := range used {
			shared := common(u.Source)
			for _, ref := range u.Refs {
				i := slices.IndexFunc(c.Services, func(n Service) bool { return n.Key == ref.Service })
				if i < 0 {
					continue
				}
				key := ref.Endpoint
				if ep, err := resolver.choose(c.Overlay(c.Services[i]), key); err == nil {
					key = ep.Key
				}
				add(c.Services[i].ID, key, "reference", u.Key, shared)
			}
			if len(u.Refs) > 0 {
				continue
			}
			list := addresses(u.Text)
			if prefix, ok := strings.CutSuffix(u.Key, "HOST"); ok {
				if port, ok := values[prefix+"PORT"]; ok {
					shared = shared && common(port.Source)
					if n, err := strconv.Atoi(port.Text); err == nil {
						list = append(list, address(u.Text, n))
					}
				}
			}
			for _, a := range list {
				// One address can belong to several services. Naming one would be a guess.
				matches := owners[a]
				if len(matches) == 0 || slices.ContainsFunc(matches, func(ep Resolved) bool { return ep.Service != matches[0].Service }) {
					continue
				}
				add(matches[0].Service, matches[0].Key, "address", u.Key, shared)
			}
		}
		links := make([]Connection, 0, len(found))
		for _, l := range found {
			links = append(links, *l)
		}
		slices.SortFunc(links, func(a, b Connection) int {
			return strings.Compare(a.Target+" "+a.Endpoint, b.Target+" "+b.Endpoint)
		})
		result = append(result, links...)
	}
	return result
}

func common(source string) bool {
	return source == environment.Workspace || source == environment.Profile
}

// address normalizes the names of this computer, so that localhost matches
// 127.0.0.1.
func address(host string, port int) string {
	host = strings.Trim(strings.TrimSuffix(strings.ToLower(host), "."), "[]")
	if class, _ := endpoint.Literal(host); class == endpoint.Loopback {
		host = "localhost"
	} else if ip, err := netip.ParseAddr(host); err == nil && ip.IsUnspecified() {
		host = "localhost"
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

var (
	keywordHost = regexp.MustCompile(`(?:^|\s)host=(\S+)`)
	keywordPort = regexp.MustCompile(`(?:^|\s)port=(\d+)`)
)

// addresses finds the destinations in URLs, host:port lists and keyword
// connection strings. Anything else in the text is ignored.
func addresses(text string) []string {
	var list []string
	if h, p := keywordHost.FindStringSubmatch(text), keywordPort.FindStringSubmatch(text); h != nil && p != nil {
		if n, err := strconv.Atoi(p[1]); err == nil {
			list = append(list, address(h[1], n))
		}
	}
	for _, token := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n,;'\"()", r) }) {
		scheme := ""
		if i := strings.Index(token, "://"); i >= 0 {
			scheme, token = token[:i], token[i+3:]
			scheme = strings.ToLower(scheme[strings.LastIndexByte(scheme, ':')+1:]) // jdbc:postgresql
		}
		if i := strings.IndexAny(token, "/?#"); i >= 0 {
			token = token[:i]
		}
		token = token[strings.LastIndexByte(token, '@')+1:]
		host, port, err := net.SplitHostPort(token)
		if err != nil {
			if scheme == "postgres" {
				scheme = "postgresql"
			}
			if n := endpoint.DefaultPort(scheme); n > 0 && token != "" {
				list = append(list, address(token, n))
			}
			continue
		}
		if n, err := strconv.Atoi(port); err == nil && host != "" {
			list = append(list, address(host, n))
		}
	}
	return list
}
