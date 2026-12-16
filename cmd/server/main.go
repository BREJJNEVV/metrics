package main

import (
	"context"
	"crypto/rsa"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/BREJJNEVV/metrics/internal/audit"
	"github.com/BREJJNEVV/metrics/internal/buildinfo"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"github.com/BREJJNEVV/metrics/internal/handler"
	"github.com/BREJJNEVV/metrics/internal/persistence"
	"github.com/BREJJNEVV/metrics/internal/repository/memory"
	"github.com/BREJJNEVV/metrics/internal/repository/postgres"
	"github.com/caarlos0/env/v11"
	"github.com/go-chi/chi"
	"github.com/go-chi/chi/middleware"
	"go.uber.org/zap"

	_ "net/http/pprof"

	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	buildVersion = "N/A"
	buildDate    = "N/A"
	buildCommit  = "N/A"
)

type flags struct {
	Address       string `env:"ADDRESS"`
	StoragePath   string `env:"FILE_STORAGE_PATH"`
	DatabaseDSN   string `env:"DATABASE_DSN"`
	Key           string `env:"KEY"`
	AuditFile     string `env:"AUDIT_FILE"`
	AuditURL      string `env:"AUDIT_URL"`
	StoreInterval int64  `env:"STORE_INTERVAL"`
	Restore       bool   `env:"RESTORE"`
	PrivatKey     string `env:"PRIVATKEY"`
}

func main() {
	var repo handler.Repository
	var pinger handler.Pinger
	var db *pgxpool.Pool
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger, err := zap.NewDevelopment()
	if err != nil {
		log.Fatal(err)
	}
	defer logger.Sync()

	fl, err := setFlagsEnv()
	if err != nil {
		logger.Fatal("fatal error", zap.Error(err))
	}
	if fl.DatabaseDSN != "" {
		db, err = pgxpool.New(ctx, fl.DatabaseDSN)
		if err != nil {
			logger.Fatal("failed to create pgx pool", zap.Error(err))
		}
		defer db.Close()

		psgsNew, err := postgres.New(db, logger, fl.DatabaseDSN)
		if err != nil {
			logger.Fatal("init repository error", zap.Error(err))
		}
		repo = psgsNew
		pinger = psgsNew

	} else if fl.StoragePath != "" {
		storage, err := persistence.NewStorage(ctx, fl.Restore, fl.StoragePath)
		if err != nil {
			logger.Fatal("fatal error", zap.Error(err))
		}
		if fl.StoreInterval > 0 {
			prstsNew := storage
			repo = prstsNew
			pinger = prstsNew
			go func() {
				ticker := time.NewTicker(time.Duration(fl.StoreInterval) * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						err := persistence.SaveMetrics(ctx, storage, fl.StoragePath)
						if err != nil {
							logger.Error("save metrics error", zap.Error(err))
						}
					}
				}
			}()
		} else {
			prstsNew := persistence.NewSyncSaver(storage, fl.StoragePath)
			repo = prstsNew
			pinger = prstsNew
		}
	} else {
		mem := memory.Create()
		repo = mem
		pinger = mem
	}

	auditor := audit.NewAuditor(ctx, logger)
	if fl.AuditFile != "" {
		fo, err := audit.NewFileObserver(fl.AuditFile)
		if err != nil {
			logger.Fatal("observer file error", zap.Error(err))
		}
		auditor.Subscribe(fo)
	}
	if fl.AuditURL != "" {
		auditor.Subscribe(audit.NewURLObserver(fl.AuditURL, &http.Client{Timeout: 5 * time.Second}))
	}
	service := handler.NewMetricService(repo, logger, auditor)
	healthHandler := handler.NewHealthHandler(pinger, logger)

	var privKey *rsa.PrivateKey
	if fl.PrivatKey != "" {
		var err error
		privKey, err = crypt.LoadPrivateKey(fl.PrivatKey)
		if err != nil {
			log.Fatal(err)
		}
	}

	r := chi.NewRouter()
	r.Use(handler.WithLogging(logger))
	if fl.Key != "" {
		r.Use(handler.HashSign(fl.Key))
	}
	if privKey != nil {
		r.Use(handler.Decrypt(privKey))
	}
	r.Use(handler.GzipDecompress)
	r.Use(handler.GzipCompress)

	r.Get("/", service.ListMetrics)
	r.Get("/ping", healthHandler.Ping)
	r.Route("/value", func(r chi.Router) {
		r.Route("/{type:.*}", func(r chi.Router) {
			r.Get("/{name:.*}", service.GetValue)
		})
	})

	r.Group(func(r chi.Router) {
		if fl.Key != "" {
			r.Use(handler.HashVerify(fl.Key))
		}
		r.Post("/update/{type:.*}/{name:.*}/{value:.*}", service.Update)
		r.Post("/update", service.UpdateJSON)
		r.Post("/update/", service.UpdateJSON)
		r.Post("/updates", service.UpdatesJSON)
		r.Post("/updates/", service.UpdatesJSON)
		r.Post("/value", service.GetValueJSON)
		r.Post("/value/", service.GetValueJSON)
	})

	r.Mount("/debug", middleware.Profiler())
	srv := http.Server{
		Handler: r,
		Addr:    fl.Address,
	}

	logger.Info("Server started", zap.String("address", fl.Address))

	buildinfo.Print(buildinfo.Info{
		Version: buildVersion,
		Date:    buildDate,
		Commit:  buildCommit,
	})

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", zap.Error(err))
			stop()
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_ = srv.Shutdown(shutdownCtx)
	auditor.Shutdown()
	logger.Info("Shutdown complete")
}

func setFlagsEnv() (flags, error) {
	var fl flags

	flag.StringVar(&fl.Address, "a", "localhost:8080", "endpoint address")
	flag.Int64Var(&fl.StoreInterval, "i", 300, "store interval")
	flag.StringVar(&fl.StoragePath, "f", "", "path to file for saving metrics")
	flag.BoolVar(&fl.Restore, "r", false, "restore previously saved metrics")
	flag.StringVar(&fl.DatabaseDSN, "d", "", "address db connection")
	flag.StringVar(&fl.Key, "k", "", "secret key")
	flag.StringVar(&fl.AuditFile, "audit-file", "", "path to audit log file")
	flag.StringVar(&fl.AuditURL, "audit-url", "", "URL to send audit logs")

	flag.Parse()

	if err := env.Parse(&fl); err != nil {
		return flags{}, fmt.Errorf("failed to parse environment variables: %w", err)
	}
	return fl, nil
}
