package health

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"stackpilot/internal/service"
)

type Config struct {
	Type            string `json:"type"`
	Enabled         bool   `json:"enabled"`
	Interval        int    `json:"interval_ms"`
	StartupInterval int    `json:"startup_interval_ms"`
	Timeout         int    `json:"timeout_ms"`
	StartupTimeout  int    `json:"startup_timeout_ms"`
	Delay           int    `json:"initial_delay_ms"`
	Failures        int    `json:"failure_threshold"`
	Successes       int    `json:"success_threshold"`
	Path            string `json:"path"`
	Method          string `json:"method"`
	Expected        string `json:"expected_status"`
	TLS             bool   `json:"tls"`
	RPC             string `json:"grpc_service"`
	Database        string `json:"database"`
	Username        string `json:"username"`
	Secret          string `json:"password_env"`
	VHost           string `json:"virtual_host"`
}

type Check struct {
	Config
	ID       string `json:"id"`
	Service  string `json:"service_id"`
	Endpoint string `json:"endpoint_id"`
	Created  string `json:"created_at"`
	Updated  string `json:"updated_at"`
}

func Defaults() Config {
	return Config{Enabled: true, Interval: 10000, StartupInterval: 1000, Timeout: 2000, StartupTimeout: 30000, Failures: 3, Successes: 1, Method: "GET", Expected: "200", VHost: "/"}
}

var envName = regexp.MustCompile(`^STACKPILOT_HEALTH_[A-Z0-9_]+$`)

func address(ep service.Endpoint) (string, error) {
	host := strings.ToLower(ep.Host)
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" || (!ip.IsLoopback() && !(ip.IsPrivate() && slices.Contains(strings.Split(os.Getenv("STACKPILOT_PROBE_IPS"), ","), host))) {
		return "", errors.New("Use localhost, a loopback IP or an approved private IP in STACKPILOT_PROBE_IPS")
	}
	return net.JoinHostPort(host, strconv.Itoa(ep.Port)), nil
}

func (c Config) Validate(ep service.Endpoint) error {
	if _, err := address(ep); err != nil {
		return err
	}
	if c.Interval < 1000 || c.Interval > 3600000 || c.StartupInterval < 100 || c.StartupInterval > 60000 || c.Timeout < 50 || c.Timeout > 30000 || c.StartupTimeout < 100 || c.StartupTimeout > 600000 || c.Delay < 0 || c.Delay >= c.StartupTimeout || c.Failures < 1 || c.Failures > 100 || c.Successes < 1 || c.Successes > 100 {
		return errors.New("Check intervals, deadlines and thresholds. Initial delay must be shorter than startup timeout")
	}
	if c.Secret != "" && !envName.MatchString(c.Secret) {
		return errors.New("Use a STACKPILOT_HEALTH_ environment variable name for credentials")
	}
	for _, s := range []string{c.Database, c.Username, c.Path, c.VHost, c.RPC, c.Secret} {
		if len(s) > 512 || strings.ContainsAny(s, "\x00\r\n") {
			return errors.New("Use single-line settings of at most 512 bytes")
		}
	}
	if c.Path != "" && (!strings.HasPrefix(c.Path, "/") || strings.ContainsAny(c.Path, "?#")) {
		return errors.New("Use a path beginning with / without query parameters")
	}
	switch c.Type {
	case "http":
		if (c.Method != "HEAD" && c.Method != "GET") || !validStatuses(c.Expected, 0) {
			return errors.New("Choose GET or HEAD and HTTP codes such as 200,204 or 200-299")
		}
	case "postgresql":
		if c.Username == "" || c.Database == "" || c.Secret == "" {
			return errors.New("PostgreSQL needs a username, database and password reference. TCP tests connectivity only")
		}
	case "redis":
		if c.Database != "" {
			if n, err := strconv.Atoi(c.Database); err != nil || n < 0 || n > 65535 {
				return errors.New("Use a numeric Redis database between 0 and 65535")
			}
		}
		if c.Username != "" && c.Secret == "" {
			return errors.New("Redis authentication needs a password reference")
		}
	case "amqp":
		if c.Username == "" || c.Secret == "" || c.Interval < 5000 || c.StartupInterval < 1000 {
			return errors.New("AMQP needs credentials and at least 1s startup and 5s monitoring intervals")
		}
	case "tcp", "grpc", "websocket":
	default:
		return errors.New("Unsupported health check type")
	}
	return nil
}

func validStatuses(s string, status int) bool {
	match := false
	for _, v := range strings.Split(s, ",") {
		a, b, ok := strings.Cut(strings.TrimSpace(v), "-")
		if !ok {
			b = a
		}
		lo, e := strconv.Atoi(a)
		hi, f := strconv.Atoi(b)
		if e != nil || f != nil || lo < 100 || hi > 599 || hi < lo {
			return false
		}
		match = match || status >= lo && status <= hi
	}
	return status == 0 || match
}

type Result struct {
	State    string    `json:"state"`
	Error    string    `json:"error,omitempty"`
	At       time.Time `json:"checked_at"`
	Duration float64   `json:"duration_ms"`
}
