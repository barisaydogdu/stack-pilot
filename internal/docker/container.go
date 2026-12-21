package docker

import (
	"cmp"
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"

	"stackpilot/internal/process"
)

var fullID = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Info holds selected inspection fields. Environment values, labels, mounts,
// commands and host configuration never leave this conversion.
type Info struct {
	process.Container
	Engine       string     `json:"engine_id"`
	Status       string     `json:"status"`
	Created      *time.Time `json:"created_at"`
	Started      *time.Time `json:"started_at"`
	Finished     *time.Time `json:"finished_at"`
	ExitCode     *int       `json:"exit_code"`
	Project      string     `json:"compose_project"`
	Compose      string     `json:"compose_service"`
	Suggestion   Suggestion `json:"suggestion"`
	OOM          bool       `json:"-"`
	TTY          bool       `json:"-"`
	StopSeconds  int        `json:"-"`
	StartFailure bool       `json:"-"`
	// Previous is the end of the run before a live one. It bounds log history.
	Previous *time.Time `json:"-"`
}

// label bounds untrusted Docker text and removes control characters.
func label(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 255 {
		s = string(r[:255])
	}
	return s
}

func moment(s string) *time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1 {
		return nil
	}
	t = t.UTC()
	return &t
}

func convert(engine string, raw container.InspectResponse) (Info, error) {
	if raw.State == nil || raw.Config == nil || !fullID.MatchString(raw.ID) {
		return Info{}, &Error{502, "docker_invalid_response", "Docker returned incomplete container details"}
	}
	c := Info{Engine: engine, Container: process.Container{
		ID: raw.ID, Short: raw.ID[:12], Name: label(strings.TrimPrefix(raw.Name, "/")), Image: label(raw.Config.Image),
		State: label(string(raw.State.Status)), Health: "not_configured", RestartCount: raw.RestartCount, Ports: ports(raw),
	}, Created: moment(raw.Created), Started: moment(raw.State.StartedAt), Finished: moment(raw.State.FinishedAt),
		Project: label(raw.Config.Labels["com.docker.compose.project"]), Compose: label(raw.Config.Labels["com.docker.compose.service"]),
		OOM: raw.State.OOMKilled, TTY: raw.Config.Tty, StopSeconds: 10, StartFailure: raw.State.Error != "",
	}
	if raw.State.Health != nil {
		switch s := string(raw.State.Health.Status); s {
		case "starting", "healthy", "unhealthy":
			c.Health = s
		case "", "none":
		default:
			c.Health = "unknown"
		}
	} else if h := raw.Config.Healthcheck; h != nil && len(h.Test) > 0 && h.Test[0] != "NONE" {
		// A container that never ran has a check but no result yet.
		c.Health = "unknown"
	}
	if c.live() {
		c.Previous, c.Finished = c.Finished, nil
	} else if c.Started != nil {
		c.ExitCode = &raw.State.ExitCode
	}
	if raw.Config.StopTimeout != nil {
		c.StopSeconds = max(0, *raw.Config.StopTimeout)
	}
	c.Status = c.describe()
	c.Suggestion = suggest(c)
	return c, nil
}

func (c Info) live() bool {
	return c.State == "running" || c.State == "paused" || c.State == "restarting"
}

func (c Info) describe() string {
	switch {
	case c.OOM && !c.live():
		return "Exited after running out of memory"
	case c.State == "exited" && c.ExitCode != nil:
		return "Exited with code " + strconv.Itoa(*c.ExitCode)
	case c.State == "":
		return "Unknown"
	}
	return strings.ToUpper(c.State[:1]) + c.State[1:]
}

// execution identifies one physical run. It survives a StackPilot restart and
// changes whenever anyone restarts the container.
func (c Info) execution() string {
	if c.Started == nil {
		return ""
	}
	return c.Short + "-" + strconv.FormatInt(c.Started.UnixNano(), 36)
}

func dialable(ip netip.Addr) string {
	ip = ip.Unmap()
	switch {
	case !ip.IsValid(), ip == netip.IPv4Unspecified():
		return "127.0.0.1"
	case ip == netip.IPv6Unspecified():
		return "::1"
	}
	return ip.String()
}

// ports prefers live bindings. Stopped containers only have the requested ones.
func ports(raw container.InspectResponse) []process.Port {
	result := []process.Port{}
	seen := map[string]bool{}
	bindings := raw.NetworkSettings != nil && raw.State.Running
	source := map[bool]func(){true: func() {
		for port, list := range raw.NetworkSettings.Ports {
			for _, b := range list {
				host, _ := strconv.Atoi(b.HostPort)
				if host > 0 {
					seen[port.String()] = true
					result = append(result, process.Port{Container: port.String(), Protocol: string(port.Proto()), HostIP: b.HostIP.String(), HostPort: host, Address: dialable(b.HostIP)})
				}
			}
		}
	}, false: func() {
		if raw.HostConfig == nil {
			return
		}
		for port, list := range raw.HostConfig.PortBindings {
			for _, b := range list {
				host, _ := strconv.Atoi(b.HostPort)
				ip := ""
				if b.HostIP.IsValid() {
					ip = b.HostIP.String()
				}
				seen[port.String()] = true
				result = append(result, process.Port{Container: port.String(), Protocol: string(port.Proto()), HostIP: ip, HostPort: host, Address: dialable(b.HostIP), Dynamic: host == 0})
			}
		}
	}}
	source[bindings]()
	for port := range raw.Config.ExposedPorts {
		if !seen[port.String()] {
			result = append(result, process.Port{Container: port.String(), Protocol: string(port.Proto())})
		}
	}
	number := func(p process.Port) int {
		n, _ := strconv.Atoi(strings.Split(p.Container, "/")[0])
		return n
	}
	slices.SortFunc(result, func(a, b process.Port) int {
		return cmp.Or(cmp.Compare(number(a), number(b)), cmp.Compare(a.Container, b.Container), cmp.Compare(len(a.HostIP), len(b.HostIP)), cmp.Compare(a.HostIP, b.HostIP), cmp.Compare(a.HostPort, b.HostPort))
	})
	return result
}

// inspect accepts only a full ID and verifies that Docker returned that ID.
func inspect(ctx context.Context, api *client.Client, engine, id string) (Info, error) {
	if !fullID.MatchString(id) {
		return Info{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	result, err := api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return Info{}, err
	}
	if result.Container.ID != id {
		return Info{}, ErrMissing
	}
	return convert(engine, result.Container)
}
