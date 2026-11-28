package gather

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/store"
)

// Runner runs gathers one at a time in the background: Start returns
// immediately, a Start while one is running is refused, and Status
// reports the current and last run. The caller (an orchestrator's
// schedule, or the "Gather now" button) decides when.
type Runner struct {
	g       *Gatherer
	timeout time.Duration

	mu           sync.Mutex
	running      bool
	startedAt    time.Time
	lastFinished time.Time
	lastStats    *store.GatherStats
	lastErr      string
}

// NewRunner returns a runner; each run is cut off after timeout.
func NewRunner(g *Gatherer, timeout time.Duration) *Runner {
	return &Runner{g: g, timeout: timeout}
}

// Status is a snapshot of the runner.
type Status struct {
	Running      bool
	StartedAt    time.Time // current run, or the last one
	LastFinished time.Time
	LastStats    *store.GatherStats
	LastErr      string
}

// Start begins a gather unless one is already running.
func (r *Runner) Start() bool {
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return false
	}
	r.running = true
	r.startedAt = time.Now()
	r.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
		defer cancel()
		started := time.Now()
		stats, err := r.g.Run(ctx)

		r.mu.Lock()
		defer r.mu.Unlock()
		r.running = false
		r.lastFinished = time.Now()
		r.lastStats = &stats
		r.lastErr = ""
		if err != nil {
			r.lastErr = err.Error()
		}
		// Metadata only: counts and timing, never items or topics.
		log.Printf("gather: done in %s: added=%d aged=%d web=%d rss=%d matched=%d warnings=%d err=%v",
			time.Since(started).Round(time.Second), stats.Added, stats.Aged, stats.WebCandidates,
			stats.RSSCandidates, stats.RSSMatched, len(stats.Errors), err)
	}()
	return true
}

// Status returns a snapshot.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return Status{Running: r.running, StartedAt: r.startedAt, LastFinished: r.lastFinished, LastStats: r.lastStats, LastErr: r.lastErr}
}
