package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, key := range []string{"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "STACKPILOT_PORT"} {
		t.Setenv(key, "")
	}
	c, err := Load()
	if err != nil || c.Port != 9473 || c.DataDir != filepath.Join(home, ".local/share/stackpilot") || c.CacheDir != filepath.Join(home, ".cache/stackpilot") || c.ConfigDir != filepath.Join(home, ".config/stackpilot") {
		t.Fatal(c, err)
	}
	for _, key := range []string{"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(key, filepath.Join(home, key))
	}
	t.Setenv("STACKPILOT_PORT", "9010")
	c, err = Load()
	if err != nil || c.Port != 9010 {
		t.Fatal(c, err)
	}
	if err = c.Prepare(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME"} {
		info, err := os.Stat(filepath.Join(home, key, "stackpilot"))
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatal(err, info)
		}
	}
	for _, port := range []string{"0", "abc", "65536", "-1"} {
		t.Setenv("STACKPILOT_PORT", port)
		if _, err = Load(); err == nil {
			t.Fatal("invalid port accepted", port)
		}
	}
}

func TestRuntimeConfigAndToken(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("STACKPILOT_PORT", "")
	t.Setenv("STACKPILOT_PARALLEL_STARTS", "3")
	t.Setenv("STACKPILOT_STOP_TIMEOUT", "750ms")
	c, err := Load()
	if err != nil || c.Parallel != 3 || c.StopTimeout.String() != "750ms" {
		t.Fatal(c, err)
	}
	if err = os.Mkdir(c.ConfigDir, 0700); err != nil {
		t.Fatal(err)
	}
	first, err := c.Token()
	if err != nil || len(first) < 26 {
		t.Fatal("token creation", err)
	}
	again, err := c.Token()
	if err != nil || first != again {
		t.Fatal("token persistence", err)
	}
	if err = os.Chmod(filepath.Join(c.ConfigDir, "api-token"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Token(); err == nil {
		t.Fatal("accepted readable token")
	}
	t.Setenv("STACKPILOT_STOP_TIMEOUT", "0s")
	if _, err = Load(); err == nil {
		t.Fatal("zero stop timeout")
	}
	t.Setenv("STACKPILOT_STOP_TIMEOUT", "")
	t.Setenv("STACKPILOT_PARALLEL_STARTS", "-1")
	if _, err = Load(); err == nil {
		t.Fatal("negative parallelism")
	}
}

func TestLogLimits(t *testing.T) {
	t.Setenv("STACKPILOT_LOG_ENTRIES", "30")
	t.Setenv("STACKPILOT_LOG_SERVICE_MIB", "2")
	t.Setenv("STACKPILOT_LOG_GLOBAL_MIB", "12")
	cfg, err := Load()
	if err != nil || cfg.Logs.Count != 30 || cfg.Logs.ServiceBytes != 2<<20 || cfg.Logs.GlobalBytes != 12<<20 {
		t.Fatal(cfg.Logs, err)
	}
	t.Setenv("STACKPILOT_LOG_ENTRIES", "0")
	if _, err = Load(); err == nil {
		t.Fatal("zero retention")
	}
}
