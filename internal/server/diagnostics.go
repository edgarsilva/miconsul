package server

import (
	"context"
	"errors"
	"runtime"
	"runtime/metrics"
	"time"

	"miconsul/internal/lib/cache"
	"miconsul/internal/lib/ringbuf"
	"miconsul/internal/models"

	"github.com/gofiber/fiber/v3"
)

type healthCheck struct {
	name  string
	check func(context.Context) error
}

// AddHealthCheck registers a dependency check that HealthReport runs and
// reports, unless the check returns cache.ErrOff. Register checks at startup,
// before the server serves requests.
func (s *Server) AddHealthCheck(name string, check func(context.Context) error) {
	s.healthChecks = append(s.healthChecks, healthCheck{name: name, check: check})
}

// RuntimeStats returns the process uptime, goroutine count and memory stats.
func (s *Server) RuntimeStats() models.RuntimeStats {
	mem := runtime.MemStats{}
	runtime.ReadMemStats(&mem)

	var uptime time.Duration
	if s != nil && !s.StartedAt.IsZero() {
		uptime = time.Since(s.StartedAt)
	}

	return models.RuntimeStats{
		LiveHeapBytes:   liveHeapBytes(),
		GCCycles:        mem.NumGC,
		Uptime:          uptime,
		Goroutines:      runtime.NumGoroutine(),
		AllocBytes:      mem.Alloc,
		TotalAllocBytes: mem.TotalAlloc,
		SysBytes:        mem.Sys,
		HeapObjects:     mem.HeapObjects,
	}
}

func liveHeapBytes() uint64 {
	sample := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(sample)
	if sample[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}

	return sample[0].Value.Uint64()
}

// StartRuntimeSampler records a runtime sample now and then every interval,
// keeping the last size samples, until ctx is cancelled. Call it once at
// startup, before the server serves requests.
func (s *Server) StartRuntimeSampler(ctx context.Context, interval time.Duration, size int) error {
	if interval <= 0 || size < 1 {
		return errors.New("runtime sampler needs a positive interval and size")
	}

	history := ringbuf.New[models.RuntimeSample](size)
	s.runtimeHistory = history
	s.runtimeSampleInterval = interval

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			stats := s.RuntimeStats()
			history.Add(models.RuntimeSample{
				At:            time.Now(),
				LiveHeapBytes: stats.LiveHeapBytes,
				Goroutines:    stats.Goroutines,
				GCCycles:      stats.GCCycles,
			})

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	return nil
}

// RuntimeSampleInterval returns how often the runtime sampler records a sample.
// It is zero until StartRuntimeSampler has run.
func (s *Server) RuntimeSampleInterval() time.Duration {
	return s.runtimeSampleInterval
}

// RuntimeHistory returns a copy of the recorded runtime samples, oldest first.
// It is empty until StartRuntimeSampler has run.
func (s *Server) RuntimeHistory() []models.RuntimeSample {
	if s.runtimeHistory == nil {
		return []models.RuntimeSample{}
	}

	return s.runtimeHistory.Snapshot()
}

// HealthReport runs the liveness, readiness and startup probes and every
// registered dependency check.
func (s *Server) HealthReport(c fiber.Ctx) models.HealthReport {
	return models.HealthReport{
		StartedAt:         s.StartedAt,
		ReadyAt:           s.ReadyAt,
		BootstrapDuration: s.BootstrapDuration,
		Uptime:            time.Since(s.StartedAt),
		Version:           s.Env.AppVersion,
		Environment:       string(s.Env.Environment),
		Livez:             livenessProbe(s)(c),
		Readyz:            readinessProbe(s)(c),
		Startupz:          startupProbe(s)(c),
		Dependencies:      s.runHealthChecks(c.Context()),
	}
}

func (s *Server) runHealthChecks(ctx context.Context) []models.HealthDependency {
	results := make([]models.HealthDependency, 0, len(s.healthChecks))
	for _, hc := range s.healthChecks {
		start := time.Now()
		err := hc.check(ctx)
		if errors.Is(err, cache.ErrOff) {
			continue
		}
		result := models.HealthDependency{Name: hc.name, OK: err == nil, Latency: time.Since(start)}
		if err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}

	return results
}
