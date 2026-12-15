// waf-scanner runs the vulnerability scans management hands over (docs/delivery/management/
// 06-may-quet-thiet-ke.md): POST /scans queues a job, a bounded pool of workers runs it against the
// zone's hostname, and the findings go back to management's callback in batches.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	metapconfig "github.com/metap-org/metap/pkg/config"
	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/shutdown"
	"github.com/metap-org/metap/pkg/kit/standard"

	"github.com/metap-org/waap/c-scanner/scan"
)

func main() {
	metapconfig.MustLoadFileFromEnv()
	metapconfig.InitLogging()
	cfg, err := scan.Load()
	if err != nil {
		slog.Error("loading config", standard.LogError, err)
		os.Exit(1)
	}

	// One signal ends both: the server stops taking jobs, running scans report themselves failed
	// and queued ones abandoned, so management never waits on a job nobody will run.
	ctx, stop := shutdown.Context(context.Background())
	defer stop()
	pool := scan.NewPool(cfg.Runner(), cfg.Workers, cfg.QueueSize)
	pool.Start(ctx)

	server := httpx.NewServer(cfg.Addr(), scan.Handler(cfg.Token, pool))
	if err := httpx.ServeContext(ctx, server, 10*time.Second); err != nil {
		slog.Error("server stopped", standard.LogError, err)
		stop()
	}
	pool.Wait()
}
