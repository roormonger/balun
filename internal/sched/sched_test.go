package sched

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// recorder remembers the order tasks started in.
type recorder struct {
	mu    sync.Mutex
	order []string
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	r.order = append(r.order, s)
	r.mu.Unlock()
}

func (r *recorder) get() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.order...)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestAutomatedJobsGoBeforeManualOnes(t *testing.T) {
	p := New(func() int { return 1 })
	p.Start(context.Background())
	defer p.Stop()
	rec := &recorder{}
	release := make(chan struct{})
	task := func(id string, prio int, block bool) Task {
		return Task{ID: id, Priority: prio, Run: func(ctx context.Context) {
			rec.add(id)
			if block {
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		}}
	}

	p.Submit(task("manual-1", PriorityManual, true)) // takes the only slot and holds it
	waitFor(t, "manual-1 to start", func() bool { return len(rec.get()) == 1 })
	p.Submit(task("manual-2", PriorityManual, false))
	p.Submit(task("manual-3", PriorityManual, false))
	p.Submit(task("auto-1", PriorityAuto, false)) // submitted last, but must start first
	p.Submit(task("auto-2", PriorityAuto, false))
	close(release)

	waitFor(t, "all tasks", func() bool { return len(rec.get()) == 5 })
	want := []string{"manual-1", "auto-1", "auto-2", "manual-2", "manual-3"}
	for i, id := range rec.get() {
		if id != want[i] {
			t.Fatalf("order %v, want %v", rec.get(), want)
		}
	}
}

func TestLimitIsRespectedAndCanChange(t *testing.T) {
	var limit atomic.Int32
	limit.Store(2)
	p := New(func() int { return int(limit.Load()) })
	p.Start(context.Background())
	defer p.Stop()

	var cur, peak atomic.Int32
	release := make(chan struct{})
	for i := 0; i < 6; i++ {
		id := string(rune('a' + i))
		p.Submit(Task{ID: id, Priority: PriorityManual, Run: func(ctx context.Context) {
			n := cur.Add(1)
			for {
				old := peak.Load()
				if n <= old || peak.CompareAndSwap(old, n) {
					break
				}
			}
			select {
			case <-release:
			case <-ctx.Done():
			}
			cur.Add(-1)
		}})
	}
	waitFor(t, "two running", func() bool { _, r := p.Counts(); return r == 2 })
	time.Sleep(30 * time.Millisecond)
	if _, r := p.Counts(); r != 2 {
		t.Fatalf("running %d, limit is 2", r)
	}

	// raising the limit takes effect when the pool is kicked
	limit.Store(4)
	p.Kick()
	waitFor(t, "four running", func() bool { _, r := p.Counts(); return r == 4 })

	close(release)
	waitFor(t, "all done", func() bool { q, r := p.Counts(); return q == 0 && r == 0 })
	if peak.Load() > 4 {
		t.Fatalf("peak concurrency %d exceeds the limit", peak.Load())
	}
}

func TestCancelQueuedAndRunning(t *testing.T) {
	p := New(func() int { return 1 })
	p.Start(context.Background())
	defer p.Stop()

	started := make(chan struct{})
	var stoppedByCancel atomic.Bool
	p.Submit(Task{ID: "run", Priority: PriorityManual, Run: func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		stoppedByCancel.Store(true)
	}})
	<-started
	ran := atomic.Bool{}
	p.Submit(Task{ID: "wait", Priority: PriorityManual, Run: func(context.Context) { ran.Store(true) }})

	if !p.Cancel("wait") {
		t.Fatal("a queued task must be cancellable")
	}
	if !p.Cancel("run") {
		t.Fatal("a running task must be cancellable")
	}
	if p.Cancel("nope") {
		t.Fatal("unknown id reported as cancelled")
	}
	waitFor(t, "the running task to stop", stoppedByCancel.Load)
	time.Sleep(30 * time.Millisecond)
	if ran.Load() {
		t.Fatal("a cancelled queued task ran")
	}
}

func TestDuplicateIDsAreIgnoredAndStopCancels(t *testing.T) {
	p := New(func() int { return 1 })
	p.Start(context.Background())
	var runs atomic.Int32
	block := make(chan struct{})
	t1 := Task{ID: "same", Priority: PriorityManual, Run: func(ctx context.Context) {
		runs.Add(1)
		select {
		case <-block:
		case <-ctx.Done():
		}
	}}
	p.Submit(t1)
	waitFor(t, "start", func() bool { return runs.Load() == 1 })
	p.Submit(t1) // already running
	p.Submit(Task{ID: "q", Priority: PriorityManual, Run: func(context.Context) {}})
	p.Submit(Task{ID: "q", Priority: PriorityManual, Run: func(context.Context) {}}) // already queued
	if q, r := p.Counts(); q != 1 || r != 1 {
		t.Fatalf("counts: queued %d running %d", q, r)
	}
	done := make(chan struct{})
	go func() { p.Stop(); close(done) }() // Stop cancels the running task's context and waits
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return")
	}
}
