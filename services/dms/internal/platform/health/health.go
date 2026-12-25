// Package health watches the services the DMS depends on.
//
// Checks run in the background, so a request to a health endpoint never causes
// calls to the services behind it.
package health

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Status is the overall state of the system.
type Status string

// Possible states.
const (
	OK          Status = "ok"
	Degraded    Status = "degraded"    // an optional service is down
	Unavailable Status = "unavailable" // a required service is down
)

// Check tests one service.
type Check struct {
	Name     string
	Required bool // without it the DMS cannot work
	Run      func(context.Context) error
}

// Report is the result of one round of checks.
type Report struct {
	Status   Status          `json:"status"`
	Services map[string]bool `json:"services"`
}

// Monitor runs checks periodically and keeps the last report.
type Monitor struct {
	checks  []Check
	timeout time.Duration
	log     *slog.Logger
	last    atomic.Pointer[Report]
}

// NewMonitor reports Unavailable until the first round has finished.
func NewMonitor(log *slog.Logger, timeout time.Duration, checks ...Check) *Monitor {
	m := &Monitor{checks: checks, timeout: timeout, log: log}
	m.last.Store(&Report{Status: Unavailable, Services: map[string]bool{}})
	return m
}

// Report returns the last result.
func (m *Monitor) Report() Report { return *m.last.Load() }

// Run checks immediately and then at every interval until ctx ends.
func (m *Monitor) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		m.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Monitor) round(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	errs := make([]error, len(m.checks))
	var wg sync.WaitGroup
	for i, c := range m.checks {
		wg.Go(func() { errs[i] = c.Run(ctx) })
	}
	wg.Wait()

	previous := m.last.Load()
	next := &Report{Status: OK, Services: make(map[string]bool, len(m.checks))}
	for i, c := range m.checks {
		up := errs[i] == nil
		next.Services[c.Name] = up
		if was, known := previous.Services[c.Name]; !known || was != up {
			if up {
				m.log.InfoContext(ctx, "service is up", "service", c.Name)
			} else {
				m.log.WarnContext(ctx, "service is down", "service", c.Name, "error", errs[i])
			}
		}
		switch {
		case up:
		case c.Required:
			next.Status = Unavailable
		case next.Status == OK:
			next.Status = Degraded
		}
	}
	m.last.Store(next)
}
