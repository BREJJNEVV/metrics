// Package config предоставляет загрузку файлов конфигурации сервера и агента
// в формате JSON.
package config

import (
	"encoding/json"
	"fmt"
	"os"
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

// LoadServer читает файл конфигурации сервера по пути path и разбирает его как JSON.
func LoadServer(path string) (ServerConfig, error) {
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

// LoadAgent читает файл конфигурации агента по пути path и разбирает его как JSON.
func LoadAgent(path string) (AgentConfig, error) {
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
