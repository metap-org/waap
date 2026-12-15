package scan

import (
	"context"
	"errors"
	"sync"
)

// recorder is a Reporter that remembers every batch, and can fail.
type recorder struct {
	mu      sync.Mutex
	batches []Batch
	jobs    []string
	fail    func(n int, batch Batch) error // n counts from 1
}

var _ Reporter = (*recorder)(nil)

func (r *recorder) Report(_ context.Context, job Job, batch Batch) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, batch)
	r.jobs = append(r.jobs, job.ScanJobID)
	if r.fail != nil {
		return r.fail(len(r.batches), batch)
	}
	return nil
}

func (r *recorder) seen() ([]Batch, []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Batch(nil), r.batches...), append([]string(nil), r.jobs...)
}

// engineFunc is an Engine from a function.
type engineFunc func(ctx context.Context, job Job, found func(Finding) error) error

var _ Engine = engineFunc(nil)

func (f engineFunc) Scan(ctx context.Context, job Job, found func(Finding) error) error {
	return f(ctx, job, found)
}

var errBoom = errors.New("boom")

func findings(n int) []Finding {
	out := make([]Finding, n)
	for i := range out {
		out[i] = Finding{Severity: "low", Category: "c", Endpoint: "/" + string(rune('a'+i%26))}
	}
	return out
}

func job(id string) Job {
	return Job{
		ScanJobID:    id,
		ScanType:     QuickScan,
		Target:       "shop.example.com",
		CallbackPath: "/internal/scan-jobs/" + id + "/findings",
	}
}

const jobID = "6f1c3c5e-3d5f-4c62-9d6e-1f6a1a2b3c4d"
