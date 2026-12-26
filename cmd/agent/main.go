package main

import (
	"context"
	"crypto/rsa"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/BREJJNEVV/metrics/internal/agent"
	"github.com/BREJJNEVV/metrics/internal/buildinfo"
	"github.com/BREJJNEVV/metrics/internal/config"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"go.uber.org/zap"
)

var (
	buildVersion = "N/A"
	buildDate    = "N/A"
	buildCommit  = "N/A"
)

func main() {
	logger, err := zap.NewDevelopment()
	if err != nil {
		log.Fatal(err)
	}
	defer logger.Sync()

	fl, err := config.SetAgentFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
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
		ticker := time.NewTicker(fl.ReportInterval)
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
		ticker := time.NewTicker(fl.PollInterval)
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
		ticker := time.NewTicker(fl.PollInterval)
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
