package core

import "testing"

func TestRehashRefreshesVFSPathFilters(t *testing.T) {
	path := writeConfigFixture(t, `
sitename_long: "WeaveFTPd"
sitename_short: "WeaveFTPd"
mode: "master"
listen_port: 21
storage_path: "./site"
acl_base_path: "/"
tls_enabled: false
hidden_vfs_paths: ["/hidden"]
exclude_vfs_paths: ["/excluded"]
master:
  listen_host: "0.0.0.0"
  control_port: 1099
`)
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg.HiddenVFSPaths = []string{"/old-hidden"}
	cfg.ExcludeVFSPaths = []string{"/old-excluded"}
	called := false
	cfg.RehashHook = func(c *Config) {
		called = true
		if len(c.HiddenVFSPaths) != 1 || c.HiddenVFSPaths[0] != "/hidden" {
			t.Errorf("hidden paths not refreshed: %v", c.HiddenVFSPaths)
		}
		if len(c.ExcludeVFSPaths) != 1 || c.ExcludeVFSPaths[0] != "/excluded" {
			t.Errorf("excluded paths not refreshed: %v", c.ExcludeVFSPaths)
		}
	}
	if _, err := cfg.Rehash(); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("rehash hook not called")
	}
}
