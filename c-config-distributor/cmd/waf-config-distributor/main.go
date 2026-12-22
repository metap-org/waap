// waf-config-distributor — the whole of control-plane today.
//
// Four concurrent jobs in one process, all shut down together:
//
//  1. subscribe — outbox events from management-plane -> recompile the affected zone (fast path).
//  2. resync — full sweep on a timer -> guarantees convergence when an event is missed.
//  3. ingest — an HTTP endpoint the edge posts telemetry batches, reports and node status to,
//     plus /health.
//  4. rollout — marks in management each config version every live edge node runs.
//
// One process rather than three because they share the same management-plane client (and therefore
// one service-account session) and the same Redis connection pool; splitting them would triple
// the login traffic and the connection count to serve the same work. If the ingest path ever
// needs to scale separately from config distribution, it is the obvious seam to cut.
//
// No UI, no CRUD, no database of its own — everything it knows comes from management-plane's API and
// everything it produces lands in Redis or back in management-plane.
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"

	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/shutdown"

	metapconfig "github.com/metap-org/metap/pkg/config"

	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/c-config-distributor/analytics"
	"github.com/metap-org/waap/c-config-distributor/config"
	"github.com/metap-org/waap/c-config-distributor/distribute"
	"github.com/metap-org/waap/c-config-distributor/ingest"
	"github.com/metap-org/waap/c-config-distributor/management"
	"github.com/metap-org/waap/c-config-distributor/resync"
	"github.com/metap-org/waap/c-config-distributor/rollout"
	"github.com/metap-org/waap/c-config-distributor/subscribe"
	"github.com/metap-org/waap/c-config-distributor/sync"
)

func main() {
	metapconfig.MustLoadFileFromEnv() // before any setting is read
	metapconfig.InitLogging()
	cfg, err := config.Load()
	if err != nil {
		slog.Error("loading config", standard.LogError, err)
		os.Exit(1)
	}

	// bg is used for all real management-plane/Redis work — never cancelled on shutdown, so an
	// in-flight compile or write finishes rather than being cut off (mirroring the Rust
	// original's plain "await a shutdown future" shape, which never threads a cancellation
	// token into the work itself). consumerCtx exists only to let the RabbitMQ consumer's own
	// reconnect loop stop trying once shutdown is requested.
	bg := context.Background()
	consumerCtx, cancelConsumer := context.WithCancel(bg)
	defer cancelConsumer()

	httpClient := httpx.DefaultClient()
	// Fails boot if it can't log in — unlike cron-scheduler, which degrades because some of its
	// job types need no credential. Here every single thing this process does needs management-plane,
	// so starting up without a session would just be a process that logs errors forever.
	token, err := httpx.StartServiceTokenSource(
		bg,
		httpClient,
		cfg.LoginURL,
		cfg.ServiceEmail,
		cfg.ServicePassword,
	)
	if err != nil {
		slog.Error("logging into management-plane", standard.LogError, err)
		os.Exit(1)
	}

	dp := management.New(cfg.ZonesURL, token)
	// What each zone was published as, recorded in management (waf.config_versions).
	versions := sync.NewRecorder(dp)
	events := analytics.New(httpClient, cfg.AnalyticsURL, cfg.AnalyticsIngestToken, token)
	distributor, err := distribute.Connect(cfg.RedisURL)
	if err != nil {
		slog.Error("connecting to redis", standard.LogError, err)
		os.Exit(1)
	}
	if err := distributor.Ping(bg); err != nil {
		slog.Error("pinging redis", standard.LogError, err)
		os.Exit(1)
	}

	// Once at boot, before anything else starts: a cold edge otherwise has no config at all
	// until either the first change event or the first timer tick, and "no config" at the edge
	// means unprotected hostnames.
	if err := resync.RunOnce(bg, dp, distributor, versions); err != nil {
		// Not fatal — the timer will retry, and refusing to boot would take the ingest endpoint
		// down with it for a problem that may well be a slow management-plane still starting up.
		slog.Error("initial resync failed, continuing", standard.LogError, err)
	}

	queue := make(chan ingest.EdgeEvent, 10_000)
	ingestState := &ingest.State{
		Queue:            queue,
		Distributor:      distributor,
		MaxRequestEvents: cfg.IngestMaxRequestEvents,
		IngestToken:      cfg.IngestToken,
		Reports:          dp,
		Nodes:            distributor,
		Requests:         events,
	}

	// One shutdown signal, three listeners.
	stop := make(chan struct{})
	go func() {
		shutdown.Wait()
		close(stop)
		cancelConsumer()
	}()

	subscribeDone := make(chan struct{})
	go func() {
		defer close(subscribeDone)
		if err := subscribe.Run(
			consumerCtx,
			cfg.AmqpURL,
			cfg.Queue,
			dp,
			distributor,
			versions,
		); err != nil {
			slog.Error("subscribe loop exited with an error", standard.LogError, err)
		}
	}()
	resyncDone := make(chan struct{})
	go func() {
		defer close(resyncDone)
		resync.RunLoop(bg, dp, distributor, versions, cfg.ResyncInterval, stop)
	}()
	// Which version every live edge node runs, marked once per version in management (UC-47).
	rolloutDone := make(chan struct{})
	go func() {
		defer close(rolloutDone)
		rollout.NewTracker(distributor, dp).Run(bg, cfg.RolloutInterval, stop)
	}()
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		ingest.RunWriter(bg, events, queue, cfg.IngestMaxBatch, stop)
	}()

	slog.Info("waf-config-distributor starting", "addr", cfg.Addr(), "zones_url", cfg.ZonesURL,
		"redis", cfg.RedisURL, "resync_seconds", cfg.ResyncInterval.Seconds())
	if err := httpx.Serve(
		cfg.Addr(),
		ingest.Router(ingestState),
	); err != nil &&
		err != http.ErrServerClosed {
		slog.Error("waf-config-distributor exited with an error", standard.LogError, err)
	}

	// Serve returns on the same shutdown signal, so by here the other three are stopping too —
	// join them so an in-flight compile or write finishes rather than being cut off.
	<-subscribeDone
	<-resyncDone
	<-writerDone
	<-rolloutDone
}
