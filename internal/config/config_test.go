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
