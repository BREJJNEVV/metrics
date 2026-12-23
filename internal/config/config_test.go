package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadServer(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:9090",
		"restore": true,
		"store_interval": "5s",
		"crypto_key": "/keys/private.pem"
	}`)

	cfg, err := LoadServer(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address == nil || *cfg.Address != "localhost:9090" {
		t.Errorf("address: %v", cfg.Address)
	}
	if cfg.StoreInterval == nil || *cfg.StoreInterval != "5s" {
		t.Errorf("store_interval: %v", cfg.StoreInterval)
	}
	if cfg.Restore == nil || !*cfg.Restore {
		t.Errorf("restore: %v", cfg.Restore)
	}
	if cfg.DatabaseDSN != nil {
		t.Error("absent field must be nil")
	}
}

func TestLoadAgent(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:9091",
		"report_interval": "10s",
		"poll_interval": "2s",
		"rate_limit": 3
	}`)

	cfg, err := LoadAgent(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address == nil || *cfg.Address != "localhost:9091" {
		t.Errorf("address: %v", cfg.Address)
	}
	if cfg.ReportInterval == nil || *cfg.ReportInterval != "10s" {
		t.Errorf("report_interval: %v", cfg.ReportInterval)
	}
	if cfg.RateLimit == nil || *cfg.RateLimit != 3 {
		t.Errorf("rate_limit: %v", cfg.RateLimit)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := LoadServer("/no/such/file.json"); err == nil {
		t.Error("expected error for missing file")
	}
	bad := writeConfig(t, `{"address": `)
	if _, err := LoadAgent(bad); err == nil {
		t.Error("expected error for invalid json")
	}
}
