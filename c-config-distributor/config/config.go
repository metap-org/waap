// Package config loads process configuration, read once at boot.
package config

import (
	"fmt"
	"time"

	"github.com/metap-org/metap/pkg/kit/env"
)

type Config struct {
	// ZonesURL serves waf.zones/ddos_policies/firewall_rules/ip_access_lists over REST
	// (/api/{entity}): management-service.
	ZonesURL string
	// AnalyticsURL is the Analytics plane's analytics-api — edge telemetry is written there in
	// batches. AnalyticsIngestToken is its ingest secret (ANALYTICS_INGEST_TOKEN on both sides).
	AnalyticsURL         string
	AnalyticsIngestToken string
	// LoginURL: a real user this process logs in as, exactly like cron-scheduler does. Not a
	// hand-minted static JWT: that pattern already caused a live outage in metap when the
	// token's TTL expired in a running deployment.
	LoginURL        string
	ServiceEmail    string
	ServicePassword string

	RedisURL string
	AmqpURL  string
	// Queue is the durable queue name. Fixed (not per-instance) so several replicas of this
	// worker share the queue and compete for messages instead of each compiling the same change.
	Queue string

	// ResyncInterval: full reconcile interval. Events can be missed — a message lands in the
	// DLQ, a replica dies mid-handle, someone edits the database directly — so the incremental
	// path is an optimisation and this sweep is what actually guarantees convergence.
	ResyncInterval time.Duration
	// RolloutInterval: how often the edge nodes' status reports are checked for a version that
	// now runs on every live node (ROLLOUT_INTERVAL_SECONDS, UC-47).
	RolloutInterval time.Duration
	// Port/Host: HTTP port for /health and the telemetry ingest endpoint.
	Port int
	Host string
	// IngestMaxBatch: ingest batching, flush when either bound is hit.
	IngestMaxBatch int
	// IngestMaxRequestEvents: reject an ingest request larger than this many events outright —
	// the edge is trusted, but an unbounded body on the highest-volume path in the system is how
	// one bad node takes the worker down.
	IngestMaxRequestEvents int
	// IngestToken: shared secret the edge presents on /ingest/events. nil in dev; when set, a
	// request without it is rejected.
	IngestToken *string
}

func Load() (Config, error) {
	serviceEmail, err := env.Require("CONTROL_SERVICE_EMAIL")
	if err != nil {
		return Config{}, err
	}
	servicePassword, err := env.Require("CONTROL_SERVICE_PASSWORD")
	if err != nil {
		return Config{}, err
	}

	return Config{
		ZonesURL:               env.String("ZONES_URL", "http://localhost:3000"),
		AnalyticsURL:           env.String("ANALYTICS_URL", "http://localhost:3030"),
		AnalyticsIngestToken:   env.String("ANALYTICS_INGEST_TOKEN", ""),
		LoginURL:               env.String("CONTROL_LOGIN_URL", "http://localhost:3000/auth/login"),
		ServiceEmail:           serviceEmail,
		ServicePassword:        servicePassword,
		RedisURL:               env.String("REDIS_URL", "redis://localhost:6379"),
		AmqpURL:                env.String("AMQP_URL", "amqp://guest:guest@localhost:5672/%2f"),
		Queue:                  env.String("CONFIG_DISTRIBUTOR_QUEUE", "waf.config-distributor"),
		ResyncInterval:         env.Seconds("RESYNC_INTERVAL_SECONDS", time.Minute),
		RolloutInterval:        env.Seconds("ROLLOUT_INTERVAL_SECONDS", 30*time.Second),
		Port:                   env.Int("PORT", 4100),
		Host:                   env.String("HOST", "0.0.0.0"),
		IngestMaxBatch:         env.Int("INGEST_MAX_BATCH", 200),
		IngestMaxRequestEvents: env.Int("INGEST_MAX_REQUEST_EVENTS", 1000),
		IngestToken:            env.Ptr("INGEST_TOKEN"),
	}, nil
}

func (c Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}
