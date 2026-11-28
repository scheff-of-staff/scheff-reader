package gather

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/scheff-of-staff/scheff-reader/internal/forager"
)

// blockingForager holds every call until released.
type blockingForager struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingForager) Gather(ctx context.Context, _ forager.Request) (*forager.Result, error) {
	b.once.Do(func() { close(b.entered) })
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &forager.Result{}, nil
}

func TestRunnerSingleFlight(t *testing.T) {
	g, _, _, _, _ := setup(t)
	bf := &blockingForager{entered: make(chan struct{}), release: make(chan struct{})}
	g.Forager = bf
	r := NewRunner(g, time.Minute)

	if !r.Start() {
		t.Fatal("first Start refused")
	}
	select {
	case <-bf.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("run never reached forager")
	}
	if r.Start() {
		t.Fatal("second Start accepted while running")
	}
	if s := r.Status(); !s.Running || s.StartedAt.IsZero() {
		t.Fatalf("status while running = %+v", s)
	}
	close(bf.release)
	deadline := time.Now().Add(5 * time.Second)
	for r.Status().Running {
		if time.Now().After(deadline) {
			t.Fatal("run never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := r.Status()
	if s.LastErr != "" || s.LastStats == nil || s.LastFinished.IsZero() {
		t.Fatalf("status after = %+v", s)
	}
	if !r.Start() {
		t.Fatal("Start refused after the run finished")
	}
	for r.Status().Running {
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRunnerTimeout(t *testing.T) {
	g, _, _, _, _ := setup(t)
	g.Forager = &blockingForager{entered: make(chan struct{}), release: make(chan struct{})}
	r := NewRunner(g, 50*time.Millisecond)
	r.Start()
	deadline := time.Now().Add(5 * time.Second)
	for r.Status().Running {
		if time.Now().After(deadline) {
			t.Fatal("timed-out run never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r.Status().LastErr == "" {
		t.Fatal("timeout not reported")
	}
}
