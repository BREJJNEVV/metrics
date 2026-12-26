package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func cleanEnv(t *testing.T) {
	t.Helper()
	for _, env := range []string{
		"CONFIG", "ADDRESS",
		"REPORT_INTERVAL", "POLL_INTERVAL", "KEY", "RATE_LIMIT", "CRYPTO_KEY",
		"STORE_INTERVAL", "FILE_STORAGE_PATH", "RESTORE",
		"DATABASE_DSN", "AUDIT_FILE", "AUDIT_URL",
	} {
		t.Setenv(env, "")
	}
}

func TestLoadServer(t *testing.T) {
	path := writeConfig(t, `{
		"address": "localhost:9090",
		"restore": true,
		"store_interval": "5s",
		"crypto_key": "/keys/private.pem"
	}`)

	cfg, err := loadServer(path)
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

	cfg, err := loadAgent(path)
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

	cleanEnv(t)
	t.Setenv("REPORT_INTERVAL", "1")

	fl, err := SetAgentFlags(nil)
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != time.Second {
		t.Errorf("ReportInterval = %v, want 1s (REPORT_INTERVAL=1 must not be ignored)", fl.ReportInterval)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := loadServer("/no/such/file.json"); err == nil {
		t.Error("expected error for missing file")
	}
	bad := writeConfig(t, `{"address": `)
	if _, err := loadAgent(bad); err == nil {
		t.Error("expected error for invalid json")
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		err  bool
	}{
		{"1", time.Second, false},
		{"300", 300 * time.Second, false},
		{"0", 0, false},
		{"300s", 300 * time.Second, false},
		{"5m", 5 * time.Minute, false},
		{"1h30m", 90 * time.Minute, false},
		{"", 0, true},
		{"  ", 0, true},
		{"-5", 0, true},
		{"-5s", 0, true},
		{"abc", 0, true},
		{"9999999999999999999", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := parseDuration(tt.in)
			if (err != nil) != tt.err {
				t.Fatalf("parseDuration(%q) err = %v, want err=%v", tt.in, err, tt.err)
			}
			if !tt.err && got != tt.want {
				t.Errorf("parseDuration(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestSetAgentFlagsReportIntervalEnv(t *testing.T) {
	cleanEnv(t)
	t.Setenv("REPORT_INTERVAL", "1")

	fl, err := SetAgentFlags(nil)
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != time.Second {
		t.Errorf("ReportInterval = %v, want 1s", fl.ReportInterval)
	}
}

func TestSetAgentFlagsPollIntervalEnv(t *testing.T) {
	cleanEnv(t)
	t.Setenv("POLL_INTERVAL", "1")

	fl, err := SetAgentFlags(nil)
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.PollInterval != time.Second {
		t.Errorf("PollInterval = %v, want 1s", fl.PollInterval)
	}
}

func TestSetAgentFlagsReportIntervalEnvWithSuffix(t *testing.T) {
	cleanEnv(t)
	t.Setenv("REPORT_INTERVAL", "30s")

	fl, err := SetAgentFlags(nil)
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != 30*time.Second {
		t.Errorf("ReportInterval = %v, want 30s", fl.ReportInterval)
	}
}

func TestSetAgentFlagsDefaults(t *testing.T) {
	cleanEnv(t)

	fl, err := SetAgentFlags(nil)
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != 10*time.Second {
		t.Errorf("ReportInterval = %v, want 10s", fl.ReportInterval)
	}
	if fl.PollInterval != 2*time.Second {
		t.Errorf("PollInterval = %v, want 2s", fl.PollInterval)
	}
	if fl.Address != "localhost:8080" {
		t.Errorf("Address = %q, want localhost:8080", fl.Address)
	}
	if fl.RateLimit != 1 {
		t.Errorf("RateLimit = %v, want 1", fl.RateLimit)
	}
}

func TestSetAgentFlagsFlagBareSeconds(t *testing.T) {
	cleanEnv(t)

	fl, err := SetAgentFlags([]string{"-r", "10", "-p", "2"})
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != 10*time.Second {
		t.Errorf("ReportInterval = %v, want 10s", fl.ReportInterval)
	}
	if fl.PollInterval != 2*time.Second {
		t.Errorf("PollInterval = %v, want 2s", fl.PollInterval)
	}
}

func TestSetAgentFlagsFlagWithSuffix(t *testing.T) {
	cleanEnv(t)

	fl, err := SetAgentFlags([]string{"-r", "1m", "-p", "500ms"})
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != time.Minute {
		t.Errorf("ReportInterval = %v, want 1m", fl.ReportInterval)
	}
	if fl.PollInterval != 500*time.Millisecond {
		t.Errorf("PollInterval = %v, want 500ms", fl.PollInterval)
	}
}

func TestSetAgentFlagsFlagOverridesEnv(t *testing.T) {
	cleanEnv(t)
	t.Setenv("REPORT_INTERVAL", "1")

	fl, err := SetAgentFlags([]string{"-r", "5"})
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != 5*time.Second {
		t.Errorf("ReportInterval = %v, want 5s (flag must win over env)", fl.ReportInterval)
	}
}

func TestSetAgentFlagsEnvOverridesFile(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, `{"report_interval": "10s", "poll_interval": "2s"}`)
	t.Setenv("REPORT_INTERVAL", "1")

	fl, err := SetAgentFlags([]string{"-c", path})
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != time.Second {
		t.Errorf("ReportInterval = %v, want 1s (env must win over file)", fl.ReportInterval)
	}
	if fl.PollInterval != 2*time.Second {
		t.Errorf("PollInterval = %v, want 2s (from file)", fl.PollInterval)
	}
}

func TestSetAgentFlagsFlagOverridesFile(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, `{"report_interval": "10s"}`)

	fl, err := SetAgentFlags([]string{"-c", path, "-r", "5"})
	if err != nil {
		t.Fatalf("SetAgentFlags: %v", err)
	}
	if fl.ReportInterval != 5*time.Second {
		t.Errorf("ReportInterval = %v, want 5s", fl.ReportInterval)
	}
}

func TestSetAgentFlagsInvalidEnv(t *testing.T) {
	cleanEnv(t)
	t.Setenv("REPORT_INTERVAL", "abc")

	if _, err := SetAgentFlags(nil); err == nil {
		t.Error("expected error for invalid REPORT_INTERVAL")
	}
}

func TestSetAgentFlagsInvalidFlag(t *testing.T) {
	cleanEnv(t)

	if _, err := SetAgentFlags([]string{"-r", "abc"}); err == nil {
		t.Error("expected error for invalid -r")
	}
}

func TestSetAgentFlagsNonPositiveIntervals(t *testing.T) {
	cleanEnv(t)

	if _, err := SetAgentFlags([]string{"-r", "0"}); err == nil {
		t.Error("expected error for -r 0")
	}
	if _, err := SetAgentFlags([]string{"-p", "0"}); err == nil {
		t.Error("expected error for -p 0")
	}
	if _, err := SetAgentFlags([]string{"-l", "0"}); err == nil {
		t.Error("expected error for -l 0")
	}
}

func TestSetServerFlagsStoreIntervalEnv(t *testing.T) {
	cleanEnv(t)
	t.Setenv("STORE_INTERVAL", "600")

	fl, err := SetServerFlags(nil)
	if err != nil {
		t.Fatalf("SetServerFlags: %v", err)
	}
	if fl.StoreInterval != 600*time.Second {
		t.Errorf("StoreInterval = %v, want 600s", fl.StoreInterval)
	}
}

func TestSetServerFlagsStoreIntervalEnvWithSuffix(t *testing.T) {
	cleanEnv(t)
	t.Setenv("STORE_INTERVAL", "5m")

	fl, err := SetServerFlags(nil)
	if err != nil {
		t.Fatalf("SetServerFlags: %v", err)
	}
	if fl.StoreInterval != 5*time.Minute {
		t.Errorf("StoreInterval = %v, want 5m", fl.StoreInterval)
	}
}

func TestSetServerFlagsStoreIntervalZero(t *testing.T) {
	cleanEnv(t)

	fl, err := SetServerFlags([]string{"-i", "0"})
	if err != nil {
		t.Fatalf("SetServerFlags: %v", err)
	}
	if fl.StoreInterval != 0 {
		t.Errorf("StoreInterval = %v, want 0", fl.StoreInterval)
	}
}

func TestSetServerFlagsStoreIntervalNegative(t *testing.T) {
	cleanEnv(t)

	if _, err := SetServerFlags([]string{"-i", "-1"}); err == nil {
		t.Error("expected error for negative store interval")
	}
}

func TestSetServerFlagsRestoreEnvParseBool(t *testing.T) {
	for _, v := range []string{"1", "true", "TRUE", "True"} {
		t.Run(v, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("RESTORE", v)

			fl, err := SetServerFlags(nil)
			if err != nil {
				t.Fatalf("SetServerFlags: %v", err)
			}
			if !fl.Restore {
				t.Errorf("Restore = false, want true for RESTORE=%q", v)
			}
		})
	}
}

func TestSetServerFlagsRestoreEnvInvalid(t *testing.T) {
	cleanEnv(t)
	t.Setenv("RESTORE", "maybe")

	if _, err := SetServerFlags(nil); err == nil {
		t.Error("expected error for invalid RESTORE")
	}
}

func TestSetServerFlagsPrecedence(t *testing.T) {
	cleanEnv(t)
	path := writeConfig(t, `{"store_interval": "10s", "address": "file:8080"}`)
	t.Setenv("STORE_INTERVAL", "5")
	t.Setenv("ADDRESS", "env:8080")

	fl, err := SetServerFlags([]string{"-c", path, "-i", "2"})
	if err != nil {
		t.Fatalf("SetServerFlags: %v", err)
	}
	if fl.StoreInterval != 2*time.Second {
		t.Errorf("StoreInterval = %v, want 2s (flag wins)", fl.StoreInterval)
	}
	if fl.Address != "env:8080" {
		t.Errorf("Address = %q, want env:8080 (env beats file)", fl.Address)
	}
}

func TestSetServerFlagsDefaults(t *testing.T) {
	cleanEnv(t)

	fl, err := SetServerFlags(nil)
	if err != nil {
		t.Fatalf("SetServerFlags: %v", err)
	}
	if fl.StoreInterval != 300*time.Second {
		t.Errorf("StoreInterval = %v, want 300s", fl.StoreInterval)
	}
	if fl.Address != "localhost:8080" {
		t.Errorf("Address = %q, want localhost:8080", fl.Address)
	}
	if fl.Restore {
		t.Error("Restore = true, want false by default")
	}
}
