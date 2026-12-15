// Package scan runs the scans management hands over and reports what they find.
//
// management decides what to scan and when (waf.scan_jobs); this package only runs one job at a
// time per worker against the one hostname it was given, and posts the findings back to
// management's callback. It holds no state beyond the jobs in its queue: a restart loses them,
// and each is reported failed on the way down so none waits forever in "queued".
package scan

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/google/uuid"
)

// Scan types management sends (waf.scan_jobs.scanType).
const (
	QuickScan = "quickScan"
	FullScan  = "fullScan"
	APIScan   = "apiScan"
)

// Job is one scan management hands over (management's scanning.ScanRequest).
type Job struct {
	ScanJobID string `json:"scanJobId"`
	ZoneID    string `json:"zoneId"`
	ScanType  string `json:"scanType"`
	// Target is the zone's hostname: the one host this job may probe.
	Target       string `json:"target"`
	CallbackPath string `json:"callbackPath"`
}

// ErrInvalidJob: a job this service will not run, whoever signed it.
var ErrInvalidJob = errors.New("invalid scan job")

// Validate refuses a job that is not exactly what management sends: a scan type this service knows,
// a bare hostname (no scheme, port, path or address) and the callback path of that very job, so a
// stolen token still cannot point the results somewhere else.
func (j Job) Validate() error {
	if _, err := uuid.Parse(j.ScanJobID); err != nil {
		return fmt.Errorf("%w: scanJobId is not a uuid", ErrInvalidJob)
	}
	switch j.ScanType {
	case QuickScan, FullScan, APIScan:
	default:
		return fmt.Errorf("%w: unknown scanType %q", ErrInvalidJob, j.ScanType)
	}
	if !isHostname(j.Target) {
		return fmt.Errorf("%w: target %q is not a hostname", ErrInvalidJob, j.Target)
	}
	if j.CallbackPath != "/internal/scan-jobs/"+j.ScanJobID+"/findings" {
		return fmt.Errorf("%w: callbackPath does not name this job", ErrInvalidJob)
	}
	return nil
}

// isHostname is true for a DNS name with at least two labels of letters, digits and hyphens.
func isHostname(s string) bool {
	if len(s) == 0 || len(s) > 253 || net.ParseIP(s) != nil {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			ok := c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
				(c >= '0' && c <= '9')
			if !ok {
				return false
			}
		}
	}
	return true
}

// Finding is one result, in the shape management's callback takes.
type Finding struct {
	Severity    string  `json:"severity"`
	Category    string  `json:"category"`
	Endpoint    string  `json:"endpoint"`
	Description *string `json:"description,omitempty"`
}

// Engine runs one scan and hands each finding to found as it comes. It returns when the scan is
// over; ctx ends it early (time limit, shutdown). An error from found stops the scan.
type Engine interface {
	Scan(ctx context.Context, job Job, found func(Finding) error) error
}

// Fixed is an engine that reports the same findings for every job: for development and tests,
// until a real engine is configured.
type Fixed struct{ Findings []Finding }

// Scan reports f.Findings.
func (f Fixed) Scan(ctx context.Context, _ Job, found func(Finding) error) error {
	for _, finding := range f.Findings {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := found(finding); err != nil {
			return err
		}
	}
	return nil
}

var _ Engine = Fixed{}
