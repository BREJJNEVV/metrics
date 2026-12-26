// Package config предоставляет загрузку файлов конфигурации сервера и агента
// в формате JSON.
package config

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// ServerConfig описывает содержимое файла конфигурации сервера.
type ServerConfig struct {
	Address       *string `json:"address"`
	Restore       *bool   `json:"restore"`
	StoreInterval *string `json:"store_interval"`
	StoreFile     *string `json:"store_file"`
	DatabaseDSN   *string `json:"database_dsn"`
	CryptoKey     *string `json:"crypto_key"`
	Key           *string `json:"key"`
	AuditFile     *string `json:"audit_file"`
	AuditURL      *string `json:"audit_url"`
}

// AgentConfig описывает содержимое файла конфигурации агента.
type AgentConfig struct {
	Address        *string `json:"address"`
	ReportInterval *string `json:"report_interval"`
	PollInterval   *string `json:"poll_interval"`
	CryptoKey      *string `json:"crypto_key"`
	Key            *string `json:"key"`
	RateLimit      *int    `json:"rate_limit"`
}

// loadServer читает файл конфигурации сервера по пути path и разбирает его как JSON.
func loadServer(path string) (ServerConfig, error) {
	var cfg ServerConfig

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read server config: %w", err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse server config: %w", err)
	}

	return cfg, nil
}

// loadAgent читает файл конфигурации агента по пути path и разбирает его как JSON.
func loadAgent(path string) (AgentConfig, error) {
	var cfg AgentConfig

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read agent config: %w", err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse agent config: %w", err)
	}

	return cfg, nil
}

// durationFlag — flag.Value, принимающий "300" "300s" "5m".
type durationFlag struct {
	d *time.Duration
}

func (f durationFlag) String() string {
	if f.d == nil {
		return ""
	}
	return f.d.String()
}

func (f durationFlag) Set(s string) error {
	d, err := parseDuration(s)
	if err != nil {
		return err
	}
	*f.d = d
	return nil
}

// maxDurationSeconds максимальное число секунд, помещающееся в time.Duration.
const maxDurationSeconds = int64(math.MaxInt64) / int64(time.Second)

// parseDuration принимает число секунд "300" "300s" "5m".
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}

	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return 0, fmt.Errorf("negative duration: %d", n)
		}
		if n > maxDurationSeconds {
			return 0, fmt.Errorf("duration too large: %d seconds", n)
		}
		return time.Duration(n) * time.Second, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	if d < 0 {
		return 0, fmt.Errorf("negative duration: %s", s)
	}
	return d, nil
}

// AgentFlags описывает итоговую конфигурацию агента.
type AgentFlags struct {
	Address        string
	Key            string
	ReportInterval time.Duration
	PollInterval   time.Duration
	RateLimit      int
	CryptoKey      string
	Config         string
}

// SetAgentFlags собирает конфигурацию агента
func SetAgentFlags(args []string) (AgentFlags, error) {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var fl AgentFlags

	fl.ReportInterval = 10 * time.Second
	fl.PollInterval = 2 * time.Second

	fs.StringVar(&fl.Address, "a", "localhost:8080", "endpoint address")
	fs.Var(durationFlag{&fl.ReportInterval}, "r", "report interval")
	fs.Var(durationFlag{&fl.PollInterval}, "p", "poll interval")
	fs.StringVar(&fl.Key, "k", "", "secret key")
	fs.IntVar(&fl.RateLimit, "l", 1, "rate limit")
	fs.StringVar(&fl.CryptoKey, "crypto-key", "", "path to public key")
	fs.StringVar(&fl.Config, "c", "", "config file path")
	fs.StringVar(&fl.Config, "config", "", "config file path")
	if err := fs.Parse(args); err != nil {
		return AgentFlags{}, err
	}
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	configPath := fl.Config
	if configPath == "" {
		configPath = os.Getenv("CONFIG")
	}
	if configPath != "" {
		if err := applyAgentFile(&fl, configPath, explicit); err != nil {
			return AgentFlags{}, err
		}
	}

	if v := os.Getenv("ADDRESS"); v != "" && !explicit["a"] {
		fl.Address = v
	}
	if v := os.Getenv("REPORT_INTERVAL"); v != "" && !explicit["r"] {
		d, err := parseDuration(v)
		if err != nil {
			return AgentFlags{}, fmt.Errorf("invalid REPORT_INTERVAL: %w", err)
		}
		fl.ReportInterval = d
	}
	if v := os.Getenv("POLL_INTERVAL"); v != "" && !explicit["p"] {
		d, err := parseDuration(v)
		if err != nil {
			return AgentFlags{}, fmt.Errorf("invalid POLL_INTERVAL: %w", err)
		}
		fl.PollInterval = d
	}
	if v := os.Getenv("KEY"); v != "" && !explicit["k"] {
		fl.Key = v
	}
	if v := os.Getenv("RATE_LIMIT"); v != "" && !explicit["l"] {
		n, err := strconv.Atoi(v)
		if err != nil {
			return AgentFlags{}, fmt.Errorf("invalid RATE_LIMIT: %w", err)
		}
		fl.RateLimit = n
	}
	if v := os.Getenv("CRYPTO_KEY"); v != "" && !explicit["crypto-key"] {
		fl.CryptoKey = v
	}

	if fl.ReportInterval <= 0 {
		return AgentFlags{}, fmt.Errorf("report interval must be positive")
	}
	if fl.PollInterval <= 0 {
		return AgentFlags{}, fmt.Errorf("poll interval must be positive")
	}
	if fl.RateLimit <= 0 {
		return AgentFlags{}, fmt.Errorf("rate limit must be positive")
	}

	return fl, nil
}

func applyAgentFile(fl *AgentFlags, path string, explicit map[string]bool) error {
	fc, err := loadAgent(path)
	if err != nil {
		return err
	}

	if fc.Address != nil && *fc.Address != "" && !explicit["a"] {
		fl.Address = *fc.Address
	}

	if fc.ReportInterval != nil && *fc.ReportInterval != "" && !explicit["r"] {
		d, err := parseDuration(*fc.ReportInterval)
		if err != nil {
			return fmt.Errorf("invalid report_interval: %w", err)
		}
		fl.ReportInterval = d
	}

	if fc.PollInterval != nil && *fc.PollInterval != "" && !explicit["p"] {
		d, err := parseDuration(*fc.PollInterval)
		if err != nil {
			return fmt.Errorf("invalid poll_interval: %w", err)
		}
		fl.PollInterval = d
	}

	if fc.CryptoKey != nil && *fc.CryptoKey != "" && !explicit["crypto-key"] {
		fl.CryptoKey = *fc.CryptoKey
	}

	if fc.Key != nil && *fc.Key != "" && !explicit["k"] {
		fl.Key = *fc.Key
	}

	if fc.RateLimit != nil && !explicit["l"] {
		if *fc.RateLimit <= 0 {
			return fmt.Errorf("invalid rate_limit: %d", *fc.RateLimit)
		}
		fl.RateLimit = *fc.RateLimit
	}

	return nil
}

// ServerFlags описывает конфигурацию сервера.
type ServerFlags struct {
	Address       string
	StoragePath   string
	DatabaseDSN   string
	Key           string
	AuditFile     string
	AuditURL      string
	StoreInterval time.Duration
	Restore       bool
	CryptoKey     string
	Config        string
}

// SetServerFlags собирает конфигурацию сервера
func SetServerFlags(args []string) (ServerFlags, error) {
	var fl ServerFlags
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fl.StoreInterval = 300 * time.Second

	fs.StringVar(&fl.Address, "a", "localhost:8080", "endpoint address")
	fs.Var(durationFlag{&fl.StoreInterval}, "i", "store interval (seconds or duration, e.g. 300 or 300s)")
	fs.StringVar(&fl.StoragePath, "f", "", "path to file for saving metrics")
	fs.BoolVar(&fl.Restore, "r", false, "restore previously saved metrics")
	fs.StringVar(&fl.DatabaseDSN, "d", "", "address db connection")
	fs.StringVar(&fl.Key, "k", "", "secret key")
	fs.StringVar(&fl.AuditFile, "audit-file", "", "path to audit log file")
	fs.StringVar(&fl.AuditURL, "audit-url", "", "URL to send audit logs")
	fs.StringVar(&fl.CryptoKey, "crypto-key", "", "path to private key")
	fs.StringVar(&fl.Config, "c", "", "config file path")
	fs.StringVar(&fl.Config, "config", "", "config file path")

	if err := fs.Parse(args); err != nil {
		return ServerFlags{}, err
	}
	explicit := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	configPath := fl.Config
	if configPath == "" {
		configPath = os.Getenv("CONFIG")
	}
	if configPath != "" {
		if err := applyServerFile(&fl, configPath, explicit); err != nil {
			return ServerFlags{}, err
		}
	}

	if v := os.Getenv("ADDRESS"); v != "" && !explicit["a"] {
		fl.Address = v
	}
	if v := os.Getenv("STORE_INTERVAL"); v != "" && !explicit["i"] {
		d, err := parseDuration(v)
		if err != nil {
			return ServerFlags{}, fmt.Errorf("invalid STORE_INTERVAL: %w", err)
		}
		fl.StoreInterval = d
	}
	if v := os.Getenv("FILE_STORAGE_PATH"); v != "" && !explicit["f"] {
		fl.StoragePath = v
	}
	if v := os.Getenv("RESTORE"); v != "" && !explicit["r"] {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return ServerFlags{}, fmt.Errorf("invalid RESTORE: %w", err)
		}
		fl.Restore = b
	}
	if v := os.Getenv("DATABASE_DSN"); v != "" && !explicit["d"] {
		fl.DatabaseDSN = v
	}
	if v := os.Getenv("KEY"); v != "" && !explicit["k"] {
		fl.Key = v
	}
	if v := os.Getenv("AUDIT_FILE"); v != "" && !explicit["audit-file"] {
		fl.AuditFile = v
	}
	if v := os.Getenv("AUDIT_URL"); v != "" && !explicit["audit-url"] {
		fl.AuditURL = v
	}
	if v := os.Getenv("CRYPTO_KEY"); v != "" && !explicit["crypto-key"] {
		fl.CryptoKey = v
	}

	return fl, nil
}

func applyServerFile(fl *ServerFlags, path string, explicit map[string]bool) error {
	fc, err := loadServer(path)
	if err != nil {
		return err
	}

	if fc.Address != nil && *fc.Address != "" && !explicit["a"] {
		fl.Address = *fc.Address
	}

	if fc.Restore != nil && !explicit["r"] {
		fl.Restore = *fc.Restore
	}

	if fc.StoreInterval != nil && *fc.StoreInterval != "" && !explicit["i"] {
		d, err := parseDuration(*fc.StoreInterval)
		if err != nil {
			return fmt.Errorf("invalid store_interval: %w", err)
		}
		fl.StoreInterval = d
	}

	if fc.StoreFile != nil && *fc.StoreFile != "" && !explicit["f"] {
		fl.StoragePath = *fc.StoreFile
	}

	if fc.DatabaseDSN != nil && *fc.DatabaseDSN != "" && !explicit["d"] {
		fl.DatabaseDSN = *fc.DatabaseDSN
	}

	if fc.CryptoKey != nil && *fc.CryptoKey != "" && !explicit["crypto-key"] {
		fl.CryptoKey = *fc.CryptoKey
	}

	if fc.Key != nil && *fc.Key != "" && !explicit["k"] {
		fl.Key = *fc.Key
	}

	if fc.AuditFile != nil && *fc.AuditFile != "" && !explicit["audit-file"] {
		fl.AuditFile = *fc.AuditFile
	}

	if fc.AuditURL != nil && *fc.AuditURL != "" && !explicit["audit-url"] {
		fl.AuditURL = *fc.AuditURL
	}

	return nil
}
