package main

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/BREJJNEVV/metrics/internal/agent"
	"github.com/BREJJNEVV/metrics/internal/buildinfo"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"go.uber.org/zap"
)

var (
	buildVersion = "N/A"
	buildDate    = "N/A"
	buildCommit  = "N/A"
)

type flags struct {
	Address        string
	Key            string
	ReportInterval int
	PollInterval   int
	RateLimit      int
	CryptoKey      string
	Config         string
}

type agentFileConfig struct {
	Address        string `json:"address"`
	ReportInterval string `json:"report_interval"`
	PollInterval   string `json:"poll_interval"`
	CryptoKey      string `json:"crypto_key"`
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

	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT)
	defer stop()

	client := &http.Client{}
	metricStorage := agent.CreateMetricStorage()
	baseURL := fmt.Sprintf("http://%s", fl.Address)

	var pubKey *rsa.PublicKey
	if fl.CryptoKey != "" {
		pubKey, err = crypt.LoadPublicKey(fl.CryptoKey)
		if err != nil {
			logger.Fatal("load public key", zap.Error(err))
		}
	}

	agentConfig := agent.New(ctx, client, baseURL, fl.Key, logger, fl.RateLimit, pubKey)

	var producers sync.WaitGroup

	producers.Add(1)
	go func() {
		defer producers.Done()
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

	producers.Add(1)
	go func() {
		defer producers.Done()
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

	producers.Add(1)
	go func() {
		defer producers.Done()
		ticker := time.NewTicker(time.Duration(fl.PollInterval) * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := agent.CollectSystemMetrics(metricStorage); err != nil {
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
	logger.Info("shutting down agent")

	producers.Wait()

	agentConfig.Submit(agent.CollectBatch(metricStorage))
	agentConfig.Shutdown()

	logger.Info("agent shutdown complete")
}

func setFlags() (flags, error) {
	var fl flags

	flag.StringVar(&fl.Address, "a", "localhost:8080", "endpoint address")
	flag.IntVar(&fl.ReportInterval, "r", 10, "report interval")
	flag.IntVar(&fl.PollInterval, "p", 2, "poll interval")
	flag.StringVar(&fl.Key, "k", "", "secret key")
	flag.IntVar(&fl.RateLimit, "l", 1, "rate limit")
	flag.StringVar(&fl.CryptoKey, "crypto-key", "", "path to public key")
	flag.StringVar(&fl.Config, "c", "", "config file path")
	flag.StringVar(&fl.Config, "config", "", "config file path")
	flag.Parse()

	explicit := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) { explicit[f.Name] = true })

	configPath := fl.Config
	if configPath == "" {
		configPath = os.Getenv("CONFIG")
	}
	if configPath != "" {
		if err := applyAgentFile(&fl, configPath, explicit); err != nil {
			return flags{}, err
		}
	}

	if v := os.Getenv("ADDRESS"); v != "" && !explicit["a"] {
		fl.Address = v
	}
	if v := os.Getenv("REPORT_INTERVAL"); v != "" && !explicit["r"] {
		if n, err := strconv.Atoi(v); err == nil {
			fl.ReportInterval = n
		}
	}
	if v := os.Getenv("POLL_INTERVAL"); v != "" && !explicit["p"] {
		if n, err := strconv.Atoi(v); err == nil {
			fl.PollInterval = n
		}
	}
	if v := os.Getenv("KEY"); v != "" && !explicit["k"] {
		fl.Key = v
	}
	if v := os.Getenv("RATE_LIMIT"); v != "" && !explicit["l"] {
		if n, err := strconv.Atoi(v); err == nil {
			fl.RateLimit = n
		}
	}
	if v := os.Getenv("CRYPTO_KEY"); v != "" && !explicit["crypto-key"] {
		fl.CryptoKey = v
	}

	return fl, nil
}

func applyAgentFile(fl *flags, path string, explicit map[string]bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var fc agentFileConfig
	if err := json.Unmarshal(data, &fc); err != nil {
		return err
	}
	if fc.Address != "" && !explicit["a"] {
		fl.Address = fc.Address
	}
	if fc.ReportInterval != "" && !explicit["r"] {
		if d, err := time.ParseDuration(fc.ReportInterval); err == nil {
			fl.ReportInterval = int(d.Seconds())
		}
	}
	if fc.PollInterval != "" && !explicit["p"] {
		if d, err := time.ParseDuration(fc.PollInterval); err == nil {
			fl.PollInterval = int(d.Seconds())
		}
	}
	if fc.CryptoKey != "" && !explicit["crypto-key"] {
		fl.CryptoKey = fc.CryptoKey
	}
	return nil
}
