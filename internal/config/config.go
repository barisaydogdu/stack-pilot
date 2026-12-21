package config

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"stackpilot/internal/docker"
	"stackpilot/internal/logstream"
)

type Config struct {
	Logs                         logstream.Limits
	ConfigDir, DataDir, CacheDir string
	Port                         int
	StopTimeout                  time.Duration
	Parallel                     int
	Home                         string
	ProjectRoots                 []string
	DockerSockets                []string
	// Keyring enables the system keyring for persistent secret values.
	Keyring bool
}

func Load() (Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, fmt.Errorf("resolve home directory: %w", err)
	}
	path := func(key, fallback string) string {
		base := os.Getenv(key)
		if !filepath.IsAbs(base) {
			base = filepath.Join(home, fallback)
		}
		return filepath.Join(base, "stackpilot")
	}
	c := Config{
		Logs:        logstream.Defaults,
		ConfigDir:   path("XDG_CONFIG_HOME", ".config"),
		DataDir:     path("XDG_DATA_HOME", ".local/share"),
		CacheDir:    path("XDG_CACHE_HOME", ".cache"),
		StopTimeout: 5 * time.Second, Parallel: 4, Port: 9473, Home: home,
		ProjectRoots: filepath.SplitList(os.Getenv("STACKPILOT_PROJECT_ROOTS")),
	}
	if raw := os.Getenv("STACKPILOT_PORT"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil || p < 1 || p > 65535 {
			return Config{}, fmt.Errorf("STACKPILOT_PORT must be between 1 and 65535")
		}
		c.Port = p
	}
	if raw := os.Getenv("STACKPILOT_STOP_TIMEOUT"); raw != "" {
		c.StopTimeout, err = time.ParseDuration(raw)
		if err != nil || c.StopTimeout <= 0 || c.StopTimeout > time.Minute {
			return Config{}, errors.New("STACKPILOT_STOP_TIMEOUT must be a positive duration up to 1m")
		}
	}
	if raw := os.Getenv("STACKPILOT_PARALLEL_STARTS"); raw != "" {
		c.Parallel, err = strconv.Atoi(raw)
		if err != nil || c.Parallel < 1 || c.Parallel > 32 {
			return Config{}, errors.New("STACKPILOT_PARALLEL_STARTS must be between 1 and 32")
		}
	}
	for _, setting := range []struct {
		key           string
		target        *int
		unit, maximum int
	}{
		{"STACKPILOT_LOG_ENTRIES", &c.Logs.Count, 1, 50000},
		{"STACKPILOT_LOG_SERVICE_MIB", &c.Logs.ServiceBytes, 1 << 20, 100},
		{"STACKPILOT_LOG_GLOBAL_MIB", &c.Logs.GlobalBytes, 1 << 20, 512},
	} {
		if raw := os.Getenv(setting.key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > setting.maximum {
				return Config{}, fmt.Errorf("%s must be between 1 and %d", setting.key, setting.maximum)
			}
			*setting.target = n * setting.unit
		}
	}
	switch raw := os.Getenv("STACKPILOT_SECRET_STORE"); raw {
	case "", "keyring":
		c.Keyring = true
	case "session":
	default:
		return Config{}, errors.New("STACKPILOT_SECRET_STORE must be keyring or session")
	}
	c.DockerSockets = docker.Sockets(os.Getenv("STACKPILOT_DOCKER_SOCKET"), home)
	return c, nil
}

func (c Config) Prepare() error {
	for _, dir := range []string{c.ConfigDir, c.DataDir, c.CacheDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("prepare directory %s: %w", dir, err)
		}
	}
	return nil
}

// Token is shared only with local clients that can read the private file.
func (c Config) Token() (string, error) {
	path := filepath.Join(c.ConfigDir, "api-token")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		token := rand.Text()
		_, err = f.WriteString(token + "\n")
		closeErr := f.Close()
		return token, errors.Join(err, closeErr)
	}
	if !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 128 {
		return "", errors.New("Expected a private api-token file (0600)")
	}
	b, err := os.ReadFile(path)
	token := strings.TrimSpace(string(b))
	if err != nil || len(token) < 26 {
		return "", errors.New("Invalid api-token file")
	}
	return token, nil
}
