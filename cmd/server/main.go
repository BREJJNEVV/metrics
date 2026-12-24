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
	"sync"
	"syscall"
	"time"

	"github.com/BREJJNEVV/metrics/internal/audit"
	"github.com/BREJJNEVV/metrics/internal/buildinfo"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"github.com/BREJJNEVV/metrics/internal/handler"
	"github.com/BREJJNEVV/metrics/internal/persistence"
	"github.com/BREJJNEVV/metrics/internal/repository/memory"
	"github.com/BREJJNEVV/metrics/internal/repository/postgres"
	"github.com/go-chi/chi"
	"github.com/go-chi/chi/middleware"
	"go.uber.org/zap"

	"github.com/BREJJNEVV/metrics/internal/config"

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

func main() {
	var repo handler.Repository
	var pinger handler.Pinger
	var db *pgxpool.Pool

	ctx, stop := signal.NotifyContext(context.Background(),
		syscall.SIGTERM, syscall.SIGINT, syscall.SIGQUIT)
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

	var saverWG sync.WaitGroup
	var finalSave func(context.Context) error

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

		finalSave = func(saveCtx context.Context) error {
			return persistence.SaveMetrics(saveCtx, storage, fl.StoragePath)
		}

		if fl.StoreInterval > 0 {
			prstsNew := storage
			repo = prstsNew
			pinger = prstsNew

			saverWG.Add(1)
			go func() {
				defer saverWG.Done()
				ticker := time.NewTicker(fl.StoreInterval)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						if err := persistence.SaveMetrics(saveCtx, storage, fl.StoragePath); err != nil {
							logger.Error("save metrics error", zap.Error(err))
						}
						cancel()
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
	if fl.CryptoKey != "" {
		privKey, err = crypt.LoadPrivateKey(fl.CryptoKey)
		if err != nil {
			log.Fatal(err)
		}
	}

	r := chi.NewRouter()
	r.Use(handler.WithLogging(logger))

	if fl.Key != "" {
		r.Use(handler.HashSign(fl.Key))
	}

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

		if privKey != nil {
			r.Use(handler.Decrypt(privKey))
		}

		r.Use(handler.GzipDecompress)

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
	logger.Info("shutting down server")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("server shutdown error", zap.Error(err))
	}

	saverWG.Wait()

	if finalSave != nil {
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer saveCancel()

		if err := finalSave(saveCtx); err != nil {
			logger.Error("final save metrics error", zap.Error(err))
		} else {
			logger.Info("metrics successfully saved before shutdown")
		}
	}

	auditor.Shutdown()
	logger.Info("server shutdown complete")
}

func setFlagsEnv() (flags, error) {
	var fl flags

	flag.StringVar(&fl.Address, "a", "localhost:8080", "endpoint address")
	flag.DurationVar(&fl.StoreInterval, "i", 300*time.Second, "store interval")
	flag.StringVar(&fl.StoragePath, "f", "", "path to file for saving metrics")
	flag.BoolVar(&fl.Restore, "r", false, "restore previously saved metrics")
	flag.StringVar(&fl.DatabaseDSN, "d", "", "address db connection")
	flag.StringVar(&fl.Key, "k", "", "secret key")
	flag.StringVar(&fl.AuditFile, "audit-file", "", "path to audit log file")
	flag.StringVar(&fl.AuditURL, "audit-url", "", "URL to send audit logs")
	flag.StringVar(&fl.CryptoKey, "crypto-key", "", "path to private key")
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
		if err := applyServerFile(&fl, configPath, explicit); err != nil {
			return flags{}, err
		}
	}

	if v := os.Getenv("ADDRESS"); v != "" && !explicit["a"] {
		fl.Address = v
	}
	if v := os.Getenv("STORE_INTERVAL"); v != "" && !explicit["i"] {
		if d, err := time.ParseDuration(v); err == nil {
			fl.StoreInterval = d
		}
	}
	if v := os.Getenv("FILE_STORAGE_PATH"); v != "" && !explicit["f"] {
		fl.StoragePath = v
	}
	if v := os.Getenv("RESTORE"); v != "" && !explicit["r"] {
		fl.Restore = v == "true"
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

func applyServerFile(fl *flags, path string, explicit map[string]bool) error {
	fc, err := config.LoadServer(path)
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
		d, err := time.ParseDuration(*fc.StoreInterval)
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
