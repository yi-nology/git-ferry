package corebridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeShellConfig(t *testing.T, yaml string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

const minimalShellConfig = `server:
  host: 127.0.0.1
  port: 8890
  mode: debug
database:
  driver: sqlite
  dsn: /tmp/gitferry-shellconfig-test.db
`

func TestLoadShellConfig_APIKeyEnvNames(t *testing.T) {
	t.Run("server env wins", func(t *testing.T) {
		t.Setenv("GIT_SYNC_SERVER_API_KEY", "server-key")
		t.Setenv("GIT_SYNC_API_KEY", "legacy-key")
		cfg, err := LoadShellConfig(writeShellConfig(t, minimalShellConfig))
		if err != nil {
			t.Fatalf("LoadShellConfig: %v", err)
		}
		if cfg.APIKey != "server-key" {
			t.Fatalf("APIKey = %q, want server-key", cfg.APIKey)
		}
	})
	t.Run("deploy secret env GIT_SYNC_API_KEY fallback", func(t *testing.T) {
		t.Setenv("GIT_SYNC_SERVER_API_KEY", "")
		t.Setenv("GIT_SYNC_API_KEY", "deploy-secret-key")
		cfg, err := LoadShellConfig(writeShellConfig(t, minimalShellConfig))
		if err != nil {
			t.Fatalf("LoadShellConfig: %v", err)
		}
		if cfg.APIKey != "deploy-secret-key" {
			t.Fatalf("APIKey = %q, want deploy-secret-key", cfg.APIKey)
		}
	})
	t.Run("yaml fallback when env empty", func(t *testing.T) {
		t.Setenv("GIT_SYNC_SERVER_API_KEY", "")
		t.Setenv("GIT_SYNC_API_KEY", "")
		cfg, err := LoadShellConfig(writeShellConfig(t, strings.Replace(minimalShellConfig, "  mode: debug\n", "  mode: debug\n  api_key: from-yaml\n", 1)))
		if err != nil {
			t.Fatalf("LoadShellConfig: %v", err)
		}
		if cfg.APIKey != "from-yaml" {
			t.Fatalf("APIKey = %q, want from-yaml", cfg.APIKey)
		}
	})
	t.Run("weak default rejected", func(t *testing.T) {
		t.Setenv("GIT_SYNC_SERVER_API_KEY", "")
		t.Setenv("GIT_SYNC_API_KEY", "change-me")
		cfg, err := LoadShellConfig(writeShellConfig(t, minimalShellConfig))
		if err != nil {
			t.Fatalf("LoadShellConfig: %v", err)
		}
		if cfg.APIKey != "" {
			t.Fatalf("APIKey = %q, want empty for weak default", cfg.APIKey)
		}
	})
}
