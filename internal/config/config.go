package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type Config struct {
	ConfigDir, DataDir, CacheDir string
	Port                         int
	Home                         string
	ProjectRoots                 []string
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
		ConfigDir: path("XDG_CONFIG_HOME", ".config"),
		DataDir:   path("XDG_DATA_HOME", ".local/share"),
		CacheDir:  path("XDG_CACHE_HOME", ".cache"),
		Port:      9473, Home: home,
		ProjectRoots: filepath.SplitList(os.Getenv("STACKPILOT_PROJECT_ROOTS")),
	}
	if raw := os.Getenv("STACKPILOT_PORT"); raw != "" {
		p, err := strconv.Atoi(raw)
		if err != nil || p < 1 || p > 65535 {
			return Config{}, fmt.Errorf("STACKPILOT_PORT must be between 1 and 65535")
		}
		c.Port = p
	}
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
