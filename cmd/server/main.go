package main

import (
	"context"
	"crypto/rsa"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/BREJJNEVV/metrics/internal/audit"
	"github.com/BREJJNEVV/metrics/internal/buildinfo"
	"github.com/BREJJNEVV/metrics/internal/config"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"github.com/BREJJNEVV/metrics/internal/handler"
	"github.com/BREJJNEVV/metrics/internal/persistence"
	"github.com/BREJJNEVV/metrics/internal/repository/memory"
	"github.com/BREJJNEVV/metrics/internal/repository/postgres"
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

	fl, err := config.SetServerFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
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
