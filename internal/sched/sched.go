// Package sched runs tasks with a shared limit on how many run at once. Tasks have a
// priority: when a slot frees up, the waiting task with the lowest priority number
// starts first (ties go to the one submitted earlier). Running tasks are never preempted.
//
// Automated jobs use PriorityAuto and one-off manual jobs PriorityManual, so as jobs
// finish, the automated ones are picked before the manual ones.
package sched

import (
	"context"
	"sync"
	"time"
)

// Priorities. Lower runs first.
const (
	PriorityAuto   = 0
	PriorityManual = 10
)

// Task is one unit of work.
type Task struct {
	ID       string
	Priority int
	// Run does the work. ctx is cancelled by Cancel or when the pool stops.
	Run func(ctx context.Context)
}

type entry struct {
	task   Task
	seq    uint64
	cancel context.CancelFunc
}

// Pool runs tasks, at most limit() at a time. limit is read every time a slot is
// considered, so changing it takes effect without restarting anything.
type Pool struct {
	limit func() int

	mu      sync.Mutex
	queue   []*entry
	running map[string]*entry
	seq     uint64
	wake    chan struct{}
	ctx     context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup
}

// New creates a pool. It does nothing until Start is called.
func New(limit func() int) *Pool {
	return &Pool{limit: limit, running: map[string]*entry{}, wake: make(chan struct{}, 1)}
}

// Start begins dispatching tasks until ctx is cancelled or Stop is called.
func (p *Pool) Start(ctx context.Context) {
	p.mu.Lock()
	p.ctx, p.stop = context.WithCancel(ctx)
	p.mu.Unlock()
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		tick := time.NewTicker(5 * time.Second) // also notices a changed limit
		defer tick.Stop()
		for {
			p.dispatch()
			select {
			case <-p.ctx.Done():
				return
			case <-p.wake:
			case <-tick.C:
			}
		}
	}()
}

// Stop cancels running tasks and waits for them to return.
func (p *Pool) Stop() {
	p.mu.Lock()
	stop := p.stop
	p.mu.Unlock()
	if stop != nil {
		stop()
	}
	p.wg.Wait()
}

// Kick makes the pool look for work now (for example after the limit was raised).
func (p *Pool) Kick() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Submit adds a task. A task with an ID that is already queued or running is ignored.
func (p *Pool) Submit(t Task) {
	p.mu.Lock()
	if _, ok := p.running[t.ID]; ok {
		p.mu.Unlock()
		return
	}
	for _, e := range p.queue {
		if e.task.ID == t.ID {
			p.mu.Unlock()
			return
		}
	}
	p.seq++
	p.queue = append(p.queue, &entry{task: t, seq: p.seq})
	p.mu.Unlock()
	p.Kick()
}

// Cancel removes a queued task, or cancels the context of a running one. It reports
// whether the ID was known.
func (p *Pool) Cancel(id string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, e := range p.queue {
		if e.task.ID == id {
			p.queue = append(p.queue[:i], p.queue[i+1:]...)
			return true
		}
	}
	if e, ok := p.running[id]; ok {
		e.cancel()
		return true
	}
	return false
}

// Counts returns how many tasks are waiting and running.
func (p *Pool) Counts() (queued, running int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.queue), len(p.running)
}

// dispatch starts waiting tasks while there are free slots.
func (p *Pool) dispatch() {
	for {
		p.mu.Lock()
		if p.ctx.Err() != nil || len(p.queue) == 0 || len(p.running) >= max(p.limit(), 1) {
			p.mu.Unlock()
			return
		}
		best := 0
		for i, e := range p.queue {
			b := p.queue[best]
			if e.task.Priority < b.task.Priority || (e.task.Priority == b.task.Priority && e.seq < b.seq) {
				best = i
			}
		}
		e := p.queue[best]
		p.queue = append(p.queue[:best], p.queue[best+1:]...)
		ctx, cancel := context.WithCancel(p.ctx)
		e.cancel = cancel
		p.running[e.task.ID] = e
		p.wg.Add(1)
		p.mu.Unlock()

		go func() {
			defer p.wg.Done()
			defer cancel()
			e.task.Run(ctx)
			p.mu.Lock()
			delete(p.running, e.task.ID)
			p.mu.Unlock()
			p.Kick()
		}()
	}
}
