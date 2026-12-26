// Package agent собирает системные метрики и отправляет их.
package agent

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand"
	"net"
	"net/http"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/BREJJNEVV/metrics/internal/compress"
	"github.com/BREJJNEVV/metrics/internal/crypt"
	"github.com/BREJJNEVV/metrics/internal/model"
	"github.com/BREJJNEVV/metrics/internal/retry"
	"github.com/BREJJNEVV/metrics/internal/sign"
	"go.uber.org/zap"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/mem"
)

// MetricsWriter предоставляет интерфейс для записи метрик.
type MetricsWriter interface {
	// SetGauge устанавливает текущее значение метрики типа Gauge.
	// Если метрика не существует, она будет создана.
	SetGauge(name string, value float64)
	// AddCounter увеличивает текущее значение метрики на указанную величину.
	// Если метрика не существует, она будет создана.
	AddCounter(name string, value int64)
}

// MetricsReader предоставляет интерфейс чтения сохраненных метрик.
type MetricsReader interface {
	// Gauges возвращает карту значений всех сохраненных метрик типа Gauge.
	// Ключ — имя метрики, значение — её текущий показатель.
	Gauges() map[string]float64
	// Counters возращает карту значений всех сохраненных метрик типа Counter.
	// Ключ — имя метрики, значение — её текущий показатель.
	Counters() map[string]int64
}

// MetricsStorage хранит метрики
type MetricsStorage struct {
	counter map[string]int64
	gauge   map[string]float64
	mu      sync.Mutex
}

type AgentConfig struct {
	Client  *http.Client
	Logger  *zap.Logger
	jobs    chan []model.Metrics
	wg      sync.WaitGroup
	BaseURL string
	Key     string
	pubKey  *rsa.PublicKey
}

func Collect(mw MetricsWriter) {
	allMetrics := runtime.MemStats{}
	runtime.ReadMemStats(&allMetrics)

	mw.SetGauge("Alloc", float64(allMetrics.Alloc))
	mw.SetGauge("BuckHashSys", float64(allMetrics.BuckHashSys))
	mw.SetGauge("Frees", float64(allMetrics.Frees))
	mw.SetGauge("GCCPUFraction", allMetrics.GCCPUFraction)
	mw.SetGauge("GCSys", float64(allMetrics.GCSys))
	mw.SetGauge("HeapAlloc", float64(allMetrics.HeapAlloc))
	mw.SetGauge("HeapIdle", float64(allMetrics.HeapIdle))
	mw.SetGauge("HeapInuse", float64(allMetrics.HeapInuse))
	mw.SetGauge("HeapObjects", float64(allMetrics.HeapObjects))
	mw.SetGauge("HeapReleased", float64(allMetrics.HeapReleased))
	mw.SetGauge("HeapSys", float64(allMetrics.HeapSys))
	mw.SetGauge("LastGC", float64(allMetrics.LastGC))
	mw.SetGauge("Lookups", float64(allMetrics.Lookups))
	mw.SetGauge("MCacheInuse", float64(allMetrics.MCacheInuse))
	mw.SetGauge("MCacheSys", float64(allMetrics.MCacheSys))
	mw.SetGauge("MSpanInuse", float64(allMetrics.MSpanInuse))
	mw.SetGauge("MSpanSys", float64(allMetrics.MSpanSys))
	mw.SetGauge("Mallocs", float64(allMetrics.Mallocs))
	mw.SetGauge("NextGC", float64(allMetrics.NextGC))
	mw.SetGauge("NumForcedGC", float64(allMetrics.NumForcedGC))
	mw.SetGauge("NumGC", float64(allMetrics.NumGC))
	mw.SetGauge("OtherSys", float64(allMetrics.OtherSys))
	mw.SetGauge("PauseTotalNs", float64(allMetrics.PauseTotalNs))
	mw.SetGauge("StackInuse", float64(allMetrics.StackInuse))
	mw.SetGauge("StackSys", float64(allMetrics.StackSys))
	mw.SetGauge("Sys", float64(allMetrics.Sys))
	mw.SetGauge("TotalAlloc", float64(allMetrics.TotalAlloc))

	mw.AddCounter("PollCount", 1)
	mw.SetGauge("RandomValue", rand.Float64())
}

func CollectSystemMetrics(mw MetricsWriter) error {
	sysMetrics, err := mem.VirtualMemory()
	if err != nil {
		return fmt.Errorf("virtual memory: %w", err)
	}
	cpuMetrics, err := cpu.Percent(0, true)
	if err != nil {
		return fmt.Errorf("cpu percent: %w", err)
	}
	mw.SetGauge("TotalMemory", float64(sysMetrics.Total))
	mw.SetGauge("FreeMemory", float64(sysMetrics.Free))

	for i, v := range cpuMetrics {
		str := fmt.Sprintf("CPUutilization%d", i+1)
		mw.SetGauge(str, v)
	}
	return nil
}

func New(ctx context.Context, client *http.Client, baseURL string, key string, logger *zap.Logger, rateLimit int, pubKey *rsa.PublicKey) *AgentConfig {
	a := &AgentConfig{
		Client:  client,
		BaseURL: baseURL,
		Key:     key,
		Logger:  logger,
		jobs:    make(chan []model.Metrics, rateLimit),
		pubKey:  pubKey,
	}
	for range rateLimit {
		a.wg.Add(1)
		go a.worker(ctx)
	}
	return a
}

func (a *AgentConfig) worker(ctx context.Context) {
	defer a.wg.Done()
	for batch := range a.jobs {
		sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		a.SendBatch(sendCtx, batch)
		cancel()
	}
}

func (a *AgentConfig) Shutdown() {
	close(a.jobs)
	a.wg.Wait()
}

func (a *AgentConfig) Submit(batch []model.Metrics) {
	a.jobs <- batch
}

func CollectBatch(mr MetricsReader) []model.Metrics {
	batch := make([]model.Metrics, 0, len(mr.Counters())+len(mr.Gauges()))

	for name, value := range mr.Counters() {
		v := value
		var metric model.Metrics
		metric.ID = name
		metric.MType = model.Counter
		metric.Delta = &v
		batch = append(batch, metric)
	}

	for name, value := range mr.Gauges() {
		v := value
		var metric model.Metrics
		metric.ID = name
		metric.MType = model.Gauge
		metric.Value = &v
		batch = append(batch, metric)
	}
	return batch
}

func (a *AgentConfig) SendBatch(ctx context.Context, batch []model.Metrics) {
	if len(batch) == 0 {
		a.Logger.Info("No sending empty batch")
		return
	}

	data, err := json.Marshal(batch)
	if err != nil {
		a.Logger.Error("error marshaling", zap.Error(err))
		return
	}

	payload, err := compress.Compress(data)
	if err != nil {
		a.Logger.Error("error compressing", zap.Error(err))
		return
	}

	encrypted := a.pubKey != nil
	if encrypted {
		payload, err = crypt.Encrypt(payload, a.pubKey)
		if err != nil {
			a.Logger.Error("error encrypting", zap.Error(err))
			return
		}
	}

	var hash string
	if a.Key != "" {
		hash = sign.Sign(payload, a.Key)
	}

	url := fmt.Sprintf("%s/updates", a.BaseURL)
	var statusCode int

	err = retry.Do(ctx, isRetriable, func() error {
		request, err := http.NewRequestWithContext(
			ctx,
			http.MethodPost,
			url,
			bytes.NewReader(payload),
		)
		if err != nil {
			return err
		}

		if encrypted {
			request.Header.Set("X-Encrypted", "rsa-oaep+aes-gcm")
			request.Header.Set("Content-Type", "application/octet-stream")
		} else {
			request.Header.Set("Content-Type", "application/json")
		}
		if hash != "" {
			request.Header.Set("HashSHA256", hash)
		}
		request.Header.Set("Content-Encoding", "gzip")

		resp, doErr := a.Client.Do(request)
		if doErr != nil {
			return doErr
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		statusCode = resp.StatusCode
		return nil
	})

	if err != nil {
		a.Logger.Error("error sending", zap.Error(err))
		return
	}

	if statusCode != http.StatusOK {
		a.Logger.Warn("unexpected status code", zap.Int("status", statusCode))
	}
}

func isRetriable(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	return false
}

func CreateMetricStorage() *MetricsStorage {
	return &MetricsStorage{
		counter: make(map[string]int64),
		gauge:   make(map[string]float64),
	}
}

func (ms *MetricsStorage) SetGauge(name string, value float64) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.gauge[name] = value
}

func (ms *MetricsStorage) AddCounter(name string, value int64) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.counter[name] += value
}

func (ms *MetricsStorage) Gauges() map[string]float64 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	copyMap := make(map[string]float64, len(ms.gauge))
	maps.Copy(copyMap, ms.gauge)
	return copyMap
}

func (ms *MetricsStorage) Counters() map[string]int64 {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	copyMap := make(map[string]int64, len(ms.counter))
	maps.Copy(copyMap, ms.counter)
	return copyMap
}

func (ms *MetricsStorage) ResetCounter(name string) {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	ms.counter[name] = 0
}
