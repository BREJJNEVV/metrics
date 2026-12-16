package main

import (
	"context"
	"crypto/rsa"
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/BREJJNEVV/metrics/internal/agent"
	"github.com/BREJJNEVV/metrics/internal/buildinfo"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"github.com/caarlos0/env/v11"
	"go.uber.org/zap"
)

var (
	buildVersion = "N/A"
	buildDate    = "N/A"
	buildCommit  = "N/A"
)

type flags struct {
	Address        string `env:"ADDRESS"`
	Key            string `env:"KEY"`
	ReportInterval int    `env:"REPORT_INTERVAL"`
	PollInterval   int    `env:"POLL_INTERVAL"`
	RateLimit      int    `env:"RATE_LIMIT"`
	CryptoKey      string `env:"CRYPTO_KEY"`
}

func main() {
	logger, err := zap.NewDevelopment()
	if err != nil {
		log.Fatal(err)
	}
	defer logger.Sync()

	fl, err := setFlags()
	if err != nil {
		logger.Fatal("fatal error", zap.Error(err))
	}

	client := &http.Client{}
	metricStorage := agent.CreateMetricStorage()
	baseURL := fmt.Sprintf("http://%s", fl.Address)
	var pubKey *rsa.PublicKey
	if fl.CryptoKey != "" {
		pubKey, err = crypt.LoadPublicKey(fl.CryptoKey)
		if err != nil {
			log.Fatal(err)
		}
	}
	ctx := context.Background()

	agentConfig := agent.New(ctx, client, baseURL, fl.Key, logger, fl.RateLimit, pubKey)

	go func() {
		ticker := time.NewTicker(time.Duration(fl.ReportInterval) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				batch := agent.CollectBatch(metricStorage)
				agentConfig.Submit(batch)
				metricStorage.ResetCounter("PollCount")
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(time.Duration(fl.PollInterval) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				agent.Collect(metricStorage)
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(time.Duration(fl.PollInterval) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				err := agent.CollectSystemMetrics(metricStorage)
				if err != nil {
					logger.Error("CollectSystemMetrics error", zap.Error(err))
				}
			}
		}
	}()

	buildinfo.Print(buildinfo.Info{
		Version: buildVersion,
		Date:    buildDate,
		Commit:  buildCommit,
	})

	<-ctx.Done()
}

func setFlags() (flags, error) {
	var fl flags

	flag.StringVar(&fl.Address, "a", "localhost:8080", "endpoint address")
	flag.IntVar(&fl.ReportInterval, "r", 10, "report interval")
	flag.IntVar(&fl.PollInterval, "p", 2, "poll interval")
	flag.StringVar(&fl.Key, "k", "", "secret key")
	flag.IntVar(&fl.RateLimit, "l", 1, "rate limit")
	flag.StringVar(&fl.CryptoKey, "crypto-key", "", "crypto-defense to sending")
	flag.Parse()

	if err := env.Parse(&fl); err != nil {
		return flags{}, fmt.Errorf("failed to parse environment variables: %w", err)
	}
	return fl, nil
}
