package scan

import (
	"context"
	"sync"
)

// Pool runs at most `workers` jobs at a time, with at most `size` waiting.
type Pool struct {
	runner Runner
	queue  chan Job

	mu     sync.Mutex
	known  map[string]bool // jobs queued or running, by scanJobId
	closed bool

	workers int
	wg      sync.WaitGroup
}

// NewPool builds a pool; Start runs it.
func NewPool(runner Runner, workers, size int) *Pool {
	return &Pool{
		runner:  runner,
		queue:   make(chan Job, size),
		known:   map[string]bool{},
		workers: workers,
	}
}

// Submission is what Submit made of a job.
type Submission int

const (
	Accepted  Submission = iota
	Duplicate            // the same job is already queued or running
	Full                 // the queue is full: management may try again later
	Stopping             // the pool no longer takes jobs
)

// Submit queues a job without waiting.
func (p *Pool) Submit(job Job) Submission {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.closed:
		return Stopping
	case p.known[job.ScanJobID]:
		return Duplicate
	}
	select {
	case p.queue <- job:
		p.known[job.ScanJobID] = true
		return Accepted
	default:
		return Full
	}
}

// Start runs the workers until ctx ends. Then the pool takes no more jobs, the running ones see
// their context end and report themselves failed, and every job still queued is reported
// abandoned. Wait returns once all of that is done.
func (p *Pool) Start(ctx context.Context) {
	for range p.workers {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case job := <-p.queue:
					p.runner.Run(ctx, job)
					p.forget(job)
				}
			}
		}()
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		<-ctx.Done()
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		for {
			select {
			case job := <-p.queue:
				p.runner.Abandon(ctx, job)
				p.forget(job)
			default:
				return
			}
		}
	}()
}

// Wait blocks until Start's workers have finished after ctx ended.
func (p *Pool) Wait() { p.wg.Wait() }

func (p *Pool) forget(job Job) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.known, job.ScanJobID)
}
