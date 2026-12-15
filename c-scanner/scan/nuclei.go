package scan

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Template tags per scan type (D2). nuclei's -tags is an OR: a template with any of them runs.
var scanTags = map[string][]string{
	QuickScan: {"exposure", "misconfig", "tech", "ssl"},
	FullScan:  {"exposure", "misconfig", "tech", "ssl", "cve"},
	APIScan:   {"api"},
}

// excludedTags never run, whatever the scan type: the scanner tests, it does not attack (D2).
var excludedTags = []string{"intrusive", "dos", "fuzz", "bruteforce"}

// Nuclei runs ProjectDiscovery's nuclei as a child process, one per job.
type Nuclei struct {
	Binary    string // path or name of the nuclei executable
	Templates string // the pinned template directory (D8)
	RateLimit int    // requests per second against the target (D5)
	// PassKey signs the pass the edge lets through unjudged and unrecorded (contracts/scannerpass).
	// Empty: no pass, and the scan meets the zone's WAF like any visitor.
	PassKey string
	// Resolver checks that the target is public before anything is sent to it (D5).
	// AllowPrivate skips that check (development against a local stand-in only).
	Resolver     Resolver
	AllowPrivate bool
}

var _ Engine = Nuclei{}

// Scan runs nuclei against job.Target and hands over each result it prints.
func (n Nuclei) Scan(ctx context.Context, job Job, found func(Finding) error) error {
	if !n.AllowPrivate {
		if err := checkPublic(ctx, n.Resolver, job.Target); err != nil {
			return err
		}
	}
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(runCtx, n.Binary, n.args(ctx, job)...)
	cmd.WaitDelay = 10 * time.Second
	stderr := &tail{limit: 4096}
	cmd.Stderr = stderr
	out, _ := cmd.StdoutPipe() // cannot fail: Stdout is not set
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting nuclei: %w", err)
	}

	reportErr := n.read(out, job, found)
	if reportErr != nil {
		stop() // nobody to hand results to: end the scan
		_, _ = io.Copy(io.Discard, out)
	}
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil: // time limit or shutdown: whatever the pipe said after the kill
		return ctx.Err()
	case reportErr != nil:
		return reportErr
	case waitErr != nil:
		return fmt.Errorf("nuclei: %w: %s", waitErr, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// args is nuclei's command line for job: the pinned templates, the scan type's tags minus the
// excluded ones, the rate limit, JSON lines out, and nothing that reaches anywhere but the target
// (no update check, no interactsh callbacks).
func (n Nuclei) args(ctx context.Context, job Job) []string {
	args := []string{
		"-u", job.Target,
		"-t", n.Templates,
		"-tags", strings.Join(scanTags[job.ScanType], ","),
		"-etags", strings.Join(excludedTags, ","),
		"-rl", strconv.Itoa(n.RateLimit),
		"-jsonl", "-silent", "-nc", "-duc", "-ni", "-or", "-ot",
	}
	if n.PassKey != "" {
		deadline, ok := ctx.Deadline()
		expiry := passExpiry(time.Now(), deadline, ok)
		args = append(args, "-H", PassHeader+": "+SignPass(n.PassKey, job.Target, expiry))
	}
	return args
}

// result is the part of a nuclei JSON line that becomes a finding (D7).
type result struct {
	TemplateID  string `json:"template-id"`
	MatcherName string `json:"matcher-name"`
	Host        string `json:"host"`
	MatchedAt   string `json:"matched-at"`
	Info        struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Severity    string `json:"severity"`
	} `json:"info"`
}

// read turns nuclei's output into findings. A line that is not a result is skipped.
func (n Nuclei) read(out io.Reader, job Job, found func(Finding) error) error {
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for lines.Scan() {
		var r result
		if json.Unmarshal(lines.Bytes(), &r) != nil || r.TemplateID == "" {
			continue
		}
		if err := found(r.finding(job)); err != nil {
			return err
		}
	}
	return lines.Err()
}

// finding maps one result: the template (and matcher, when one template reports several
// things, as technology detection does) is the category, where it matched the endpoint.
func (r result) finding(job Job) Finding {
	category := r.TemplateID
	if r.MatcherName != "" {
		category += ":" + r.MatcherName
	}
	endpoint := r.MatchedAt
	if endpoint == "" {
		endpoint = r.Host
	}
	if endpoint == "" {
		endpoint = job.Target
	}
	f := Finding{
		Severity: severity(r.Info.Severity),
		Category: category,
		Endpoint: endpoint,
	}
	text := strings.TrimSpace(r.Info.Name + "\n\n" + strings.TrimSpace(r.Info.Description))
	if text != "" {
		f.Description = &text
	}
	return f
}

// severity maps nuclei's severity onto the finding's five levels; anything else is info.
func severity(s string) string {
	switch s = strings.ToLower(s); s {
	case "low", "medium", "high", "critical":
		return s
	default:
		return "info"
	}
}

// tail keeps the last limit bytes written to it: the end of nuclei's stderr, for the error.
type tail struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - t.limit; extra > 0 {
		t.buf = bytes.Clone(t.buf[extra:])
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
