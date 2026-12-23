// waf-edge — the mitigation engine. The part of this product that actually blocks a request.
//
// # Why this is not built on metap
//
// Everything else in this repo is: the portal is metadata-driven CRUD, and that is the right
// tool for config that changes shape as the business learns. This is the opposite problem —
// fixed shape, enormous volume, latency measured per request — so it is a plain net/http server
// with a short dependency list and no framework between it and the socket.
//
// # What it is allowed to know
//
// Only what control-plane compiled into Redis (package ruleset). It never reads management-plane's
// database, never calls its API, and never learns an entity name. Telemetry goes back up through
// control-plane for the same reason.
//
// # Request path
//
//	request -> Host -> zone snapshot (in-memory, no I/O)
//	        -> a valid scanner pass for this host (package scannerpass): proxy, no rule, no event
//	        -> Under Attack mode: no clearance and not on an IP access list -> challenge
//	        -> evaluate: IP access lists, rules by priority (first match wins), then DDoS budget
//	        -> block / challenge / log
//	        -> allowed: proxy to origin
//	        -> non-allow: queue a SecurityEvent (never blocking)
//
// # Scope
//
// Reverse proxy adequate for a demo, not a CDN: HTTP only (TLS termination is expected in
// front), buffered request bodies, no origin health checking or failover, no GeoIP database of
// its own. Each of those is called out where it lives rather than implied to work.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/metap-org/metap/pkg/kit/standard"
	"github.com/metap-org/waap/e-edge/cache"
	"github.com/metap-org/waap/e-edge/clearance"
	"github.com/metap-org/waap/e-edge/clientip"
	"github.com/metap-org/waap/e-edge/config"
	"github.com/metap-org/waap/e-edge/evaluate"
	"github.com/metap-org/waap/e-edge/pages"
	"github.com/metap-org/waap/e-edge/proxy"
	"github.com/metap-org/waap/e-edge/ratelimit"
	"github.com/metap-org/waap/e-edge/report"
	"github.com/metap-org/waap/e-edge/ruleset"
	"github.com/metap-org/waap/e-edge/scannerpass"
	"github.com/metap-org/waap/e-edge/status"
	"github.com/metap-org/waap/e-edge/telemetry"

	"github.com/metap-org/metap/pkg/kit/httpx"
	"github.com/metap-org/metap/pkg/kit/shutdown"
)

type edge struct {
	config    config.Config
	cache     *cache.RuleSetCache
	limiter   *ratelimit.RateLimiter
	telemetry *telemetry.Telemetry
	clients   *proxy.Clients
	clientIPs clientip.Resolver
	scanner   scannerpass.Verifier
	reports   report.Sender
	requests  *status.Counter
}

func main() {
	slog.SetDefault(
		slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo})),
	)
	cfg := config.Load()

	header := ""
	if cfg.ClientIPHeader != nil {
		header = *cfg.ClientIPHeader
	}
	clientIPs, err := clientip.New(header, cfg.TrustedProxies)
	if err != nil {
		slog.Error("client address configuration", standard.LogError, err)
		os.Exit(1)
	}

	ruleCache, err := cache.New(cfg.RedisURL)
	if err != nil {
		slog.Error("building rule-set cache", standard.LogError, err)
		os.Exit(1)
	}
	// Fatal on purpose: a node that starts with no rule-sets answers every request with
	// "unknown host", which to every zone it should be serving is indistinguishable from a
	// total outage.
	bg := context.Background()
	if err := ruleCache.LoadInitial(bg); err != nil {
		slog.Error("loading initial rule-sets", standard.LogError, err)
		os.Exit(1)
	}

	limiter := ratelimit.New()
	tel := telemetry.New(cfg.TelemetryBuffer)

	// Background loops stop only after the server has drained, so events queued by the last
	// in-flight requests still reach the shipper's final flush.
	stopLoops := make(chan struct{})

	go ruleCache.RunRefreshLoop(bg, cfg.RefreshInterval, stopLoops)
	go telemetry.RunShipper(
		tel,
		cfg.IngestURL,
		cfg.IngestToken,
		cfg.TelemetryMaxBatch,
		cfg.TelemetryFlushInterval,
		stopLoops,
	)
	// Which config version this node runs, for the rollout of each version (UC-47), and how many
	// requests each zone served (ADR-0053, D8).
	requests := &status.Counter{}
	if cfg.StatusURL != "" {
		go status.Run(bg, status.Reporter{
			URL:      cfg.StatusURL,
			Token:    cfg.IngestToken,
			NodeID:   cfg.NodeID,
			Client:   httpx.NewClient(5 * time.Second),
			Requests: requests,
		}, ruleCache.Versions, cfg.StatusInterval, stopLoops)
	}
	// Rate-limit counters are pruned on a timer rather than during Check so the request path
	// never pays for cleanup.
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopLoops:
				return
			case <-ticker.C:
				limiter.Prune()
			}
		}
	}()

	e := &edge{
		config:    cfg,
		cache:     ruleCache,
		limiter:   limiter,
		telemetry: tel,
		clients:   proxy.NewClients(),
		clientIPs: clientIPs,
		scanner:   scannerpass.New(cfg.ScannerBypassKeys),
		reports: report.Sender{
			URL:    cfg.ReportURL,
			Token:  cfg.IngestToken,
			Client: httpx.NewClient(5 * time.Second),
		},
		requests: requests,
	}

	ctx, stop := shutdown.Context(bg)
	defer stop()
	// Recover so a panic in rule evaluation is a logged 500 rather than a dropped connection.
	// ReadTimeout is explicit because the body is buffered up to MaxRequestBodyBytes and the
	// shared default (60s) is tuned for API bodies, not uploads through a proxy.
	server := &http.Server{
		Addr:        cfg.ListenAddr,
		Handler:     httpx.Recover(http.HandlerFunc(e.handle)),
		ReadTimeout: 2 * time.Minute,
	}
	slog.Info("waf-edge starting", "listen_addr", cfg.ListenAddr, "zones", ruleCache.ZoneCount())
	// Returns immediately if the listener fails (e.g. port in use) instead of idling until a
	// signal arrives, as the hand-rolled loop this replaced did.
	serveErr := httpx.ServeContext(ctx, server, 10*time.Second)
	close(stopLoops)
	if serveErr != nil {
		slog.Error("waf-edge exited with an error", standard.LogError, serveErr)
		os.Exit(1)
	}
	slog.Info("shut down cleanly")
}

func (e *edge) handle(w http.ResponseWriter, r *http.Request) {
	// Operational endpoints, answered before any zone lookup so they work even with no config
	// loaded at all.
	if r.URL.Path == "/__edge/health" {
		sent, dropped := e.telemetry.Stats()
		w.Header().Set(standard.HeaderContentType, standard.MediaTypeJSON)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(
			[]byte(
				healthJSON(
					e.cache.ZoneCount(),
					e.cache.Epoch(),
					e.limiter.TrackedKeys(),
					sent,
					dropped,
				),
			),
		)
		return
	}

	// A blocked visitor's report (package report): checked here, passed to the control plane.
	if r.URL.Path == pages.ReportPath && r.Method == http.MethodPost && e.config.ReportURL != "" {
		e.report(w, r)
		return
	}

	host := hostOf(r)
	zone, ok := e.cache.ZoneFor(host)
	if !ok {
		pages.UnknownHost(w)
		return
	}

	// HSTS (ADR-0056) on every https response of the zone, the edge's own pages included.
	proto := e.clientIPs.Proto(r)
	if hsts := zone.HSTSHeader(); hsts != "" && proto == "https" {
		w.Header().Set(proxy.HeaderHSTS, hsts)
	}

	ip, fromCDN := e.clientIP(r, zone)
	ipText := ip.String()

	// The product's own scanner, testing this zone: passed to the origin as is, neither judged nor
	// recorded, so a scan shows the origin's weaknesses and never fills the customer's event log.
	// The pass never reaches the origin, valid or not.
	pass := r.Header.Get(scannerpass.Header)
	r.Header.Del(scannerpass.Header)
	if e.scanner.Valid(pass, host, time.Now()) {
		e.passThrough(w, r, zone, ipText, host)
		return
	}
	// A zone that takes requests only through its CDN refuses one that went around it (ADR-0054).
	if zone.ClientIP != nil && zone.ClientIP.CDNOnly && !fromCDN && zone.Status == "active" {
		ray := pages.RayID()
		e.record(
			zone,
			triggeredByCDNOnly,
			zone.ZoneID,
			"Only through the zone's CDN",
			ruleset.ActionBlock,
			true,
			ipText,
			r.URL.Path,
			ray,
		)
		pages.Blocked(w, ray, "")
		return
	}
	// A real request of the zone, counted for its log-only period (the scanner's are not).
	e.requests.Add(zone.ZoneID)
	// A plain http request of a zone that wants https goes there before any rule is evaluated
	// (ADR-0056); the scanner's pass and the CDN-only refusal above come first.
	if proto == "http" && zone.RedirectsToHTTPS() {
		if target, ok := httpsURL(host, r.URL); ok {
			// The host is the zone's, checked to be a plain hostname: never another site's.
			// nosemgrep: go.lang.security.injection.open-redirect.open-redirect
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
	}
	country := ""
	if e.config.GeoCountryHeader != nil {
		country = r.Header.Get(*e.config.GeoCountryHeader)
	}

	ctx := evaluate.RequestContext{
		Method:       r.Method,
		Path:         r.URL.Path,
		Query:        r.URL.RawQuery,
		ClientIP:     ip,
		ClientIPText: ipText,
		UserAgent:    r.Header.Get("User-Agent"),
		Headers:      r.Header,
		Country:      country,
	}

	visitor := &visitor{
		edge:   e,
		w:      w,
		r:      r,
		zoneID: zone.ZoneID,
		ip:     ipText,
	}

	// A gate, not a verdict: a client that passes it still meets every rule and DDoS policy below.
	if zone.UnderAttack(time.Now()) && !evaluate.InAccessList(zone, &ctx) && !visitor.cleared() {
		ray := pages.RayID()
		e.record(
			zone,
			"underAttack",
			zone.ZoneID,
			"Under Attack mode",
			ruleset.ActionChallenge,
			true,
			ipText,
			r.URL.Path,
			ray,
		)
		e.challenge(w, zone.ZoneID, ipText, ray)
		return
	}

	decision, matched := evaluate.Evaluate(zone, &ctx, e.limiter)
	if !matched {
		e.passThrough(w, r, zone, ipText, host)
		return
	}

	action := decision.EffectiveAction(*zone)
	ray := pages.RayID()

	// Reported before the response is built, so an event exists even for a request the origin
	// never sees. The REAL verdict, not the monitor-mode downgrade — seeing what enforcing would
	// have done is the entire point of monitor mode.
	e.record(
		zone,
		decision.TriggeredBy,
		decision.TriggeredByID,
		decision.TriggeredByName,
		decision.Action,
		action == decision.Action,
		ipText,
		r.URL.Path,
		ray,
	)

	switch action {
	case ruleset.ActionBlock:
		pages.Blocked(w, ray, e.reportToken(zone.ZoneID, ipText, ray, r.URL.Path))
	case ruleset.ActionChallenge:
		// A client that already passed a challenge for this zone and IP is let through rather
		// than looped forever on the interstitial.
		if visitor.cleared() {
			e.passThrough(w, r, zone, ipText, host)
			return
		}
		e.challenge(w, zone.ZoneID, ipText, ray)
	default:
		// Log and Allow both pass the request on: the event above is the whole effect of a log
		// rule, and this is also the branch every decision takes in monitor mode.
		e.passThrough(w, r, zone, ipText, host)
	}
}

// triggeredByCDNOnly names the events of requests refused for not coming through the zone's CDN.
const triggeredByCDNOnly = "cdnOnly"

// httpsURL is the https address of a plain http request: the zone's hostname (port dropped: https
// has its own), the same path and query. A host that is not plain hostname characters gets none,
// so a Host header such as "shop.test:@evil.test" can never send the visitor to another site.
func httpsURL(host string, u *url.URL) (string, bool) {
	plain := func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-')
	}
	if host == "" || strings.IndexFunc(host, plain) >= 0 {
		return "", false
	}
	target := url.URL{
		Scheme:   "https",
		Host:     host,
		Path:     u.Path,
		RawQuery: u.RawQuery,
	}
	return target.String(), true
}

// hostOf is the request's hostname without the port: a zone is keyed by hostname, and
// example.com:8080 is the same zone.
func hostOf(r *http.Request) string {
	host, _, found := strings.Cut(r.Host, ":")
	if !found {
		return r.Host
	}
	return host
}

// clientIP is who is calling, for zone (nil: no zone): behind the zone's own CDN, the address its
// header names when the request came through the CDN (ADR-0054). fromCDN says it did.
func (e *edge) clientIP(r *http.Request, zone *ruleset.CompiledZone) (ip net.IP, fromCDN bool) {
	if zone == nil || zone.ClientIP == nil {
		return e.clientIPs.Of(r), false
	}
	return e.clientIPs.OfZone(r, &clientip.Zone{
		Header:  zone.ClientIP.Header,
		Trusted: zone.ClientIP.Prefixes(),
	})
}

// record queues a SecurityEvent. It never blocks: a full buffer drops the event, not the request.
func (e *edge) record(
	zone *ruleset.CompiledZone,
	by, byID, byName string,
	action ruleset.Action,
	enforced bool,
	ip, path, ray string,
) {
	e.telemetry.Record(telemetry.SecurityEvent{
		ZoneID:          zone.ZoneID,
		TriggeredBy:     by,
		TriggeredByID:   byID,
		TriggeredByName: byName,
		Action:          action.EventName(),
		SourceIP:        ip,
		RequestPath:     path,
		RayID:           ray,
		OccurredAt:      telemetry.NowRFC3339(),
		Enforced:        enforced,
	})
}

// reportToken is the block page's report form token, or "" when reports are off.
func (e *edge) reportToken(zoneID, ip, ray, path string) string {
	if e.config.ReportURL == "" {
		return ""
	}
	return report.Issue(e.config.ClearanceSecret, report.Claims{
		ZoneID: zoneID,
		IP:     ip,
		Ray:    ray,
		Path:   telemetry.MaskPath(path),
		Expiry: time.Now().Add(report.TTL).Unix(),
	})
}

// report takes a blocked visitor's report: a token this fleet signed for this address, a few per
// address at a time, then on to the control plane.
func (e *edge) report(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		pages.ReportRefused(w, http.StatusBadRequest, "The form could not be read.")
		return
	}
	// The address the block page signed the token for: the same zone-aware one.
	var zone *ruleset.CompiledZone
	if z, ok := e.cache.ZoneFor(hostOf(r)); ok {
		zone = z
	}
	resolved, _ := e.clientIP(r, zone)
	ip := resolved.String()
	claims, ok := report.Verify(e.config.ClearanceSecret, r.PostForm.Get("token"), ip, time.Now())
	if !ok {
		pages.ReportRefused(
			w,
			http.StatusForbidden,
			"This form has expired or belongs to another visitor. Reload the blocked page and try again.",
		)
		return
	}
	if e.limiter.Check("report|"+ip, reportsPerWindow, reportWindow) {
		pages.ReportRefused(w, http.StatusTooManyRequests,
			"Too many reports from this address. Try again later.")
		return
	}
	sent, err := report.New(claims, r.PostForm.Get("description"), r.PostForm.Get("contact"))
	if err != nil {
		pages.ReportRefused(w, http.StatusBadRequest,
			"Say what you were trying to do (at most 2000 characters).")
		return
	}
	if err := e.reports.Send(r.Context(), sent); err != nil {
		slog.Warn("report not delivered", "ray", claims.Ray, standard.LogError, err)
		pages.ReportRefused(w, http.StatusBadGateway,
			"The report could not be delivered. Try again in a few minutes.")
		return
	}
	pages.ReportReceived(w, claims.Ray)
}

// reportsPerWindow reports per reportWindow from one address. The window stays within the
// limiter's idle eviction (5 minutes), which would otherwise reset a longer one; every report also
// needs a token from a real block of that address within the hour.
const (
	reportsPerWindow = 2
	reportWindow     = 5 * time.Minute
)

func (e *edge) challenge(w http.ResponseWriter, zoneID, ip, ray string) {
	puzzle := clearance.NewPuzzle(
		e.config.ClearanceSecret,
		zoneID,
		ip,
		e.config.ChallengeDifficulty,
	)
	pages.Challenge(w, puzzle, clearance.SolutionCookie(e.config.ClearanceCookie), ray)
}

// visitor answers "has this client passed a challenge for this zone" once per request.
type visitor struct {
	edge       *edge
	w          http.ResponseWriter
	r          *http.Request
	zoneID, ip string
	asked      bool
	ok         bool
}

// cleared reports whether the request carries a clearance, or a solved puzzle, in which case the
// response hands out the clearance and drops the solution.
func (v *visitor) cleared() bool {
	if v.asked {
		return v.ok
	}
	v.asked = true
	cfg := v.edge.config
	cookies := v.r.Header.Get("Cookie")
	if clearance.Verify(cookies, cfg.ClearanceCookie, cfg.ClearanceSecret, v.zoneID, v.ip) {
		v.ok = true
	} else if clearance.VerifySolution(cookies, cfg.ClearanceCookie, cfg.ClearanceSecret, v.zoneID, v.ip, cfg.ChallengeDifficulty) {
		v.w.Header().
			Add("Set-Cookie", clearance.Issue(cfg.ClearanceCookie, cfg.ClearanceSecret, v.zoneID, v.ip, cfg.ClearanceTTL))
		v.w.Header().
			Add("Set-Cookie", clearance.Expire(clearance.SolutionCookie(cfg.ClearanceCookie)))
		v.ok = true
	}
	return v.ok
}

func (e *edge) passThrough(
	w http.ResponseWriter,
	r *http.Request,
	zone *ruleset.CompiledZone,
	clientIP, host string,
) {
	base, hostHeader, noVerify := zone.Upstream()
	if err := proxy.Forward(
		e.clients,
		w,
		r,
		proxy.Upstream{
			Base:       base,
			HostHeader: hostHeader,
			NoVerify:   noVerify,
		},
		proxy.Hop{
			ClientIP:   clientIP,
			Host:       host,
			Proto:      e.clientIPs.Proto(r),
			OriginAuth: zone.OriginAuth,
		},
		e.config.MaxRequestBodyBytes,
	); err != nil {
		var perr *proxy.Error
		if errors.As(err, &perr) && perr.Kind == proxy.ErrBodyTooLarge {
			pages.PayloadTooLarge(w, pages.RayID())
			return
		}
		slog.Warn(
			"origin request failed",
			"hostname",
			zone.Hostname,
			"origin",
			base,
			standard.LogError,
			err,
		)
		pages.OriginUnreachable(w, pages.RayID())
	}
}

func healthJSON(zones int, epoch uint64, rateLimitKeys int, sent, dropped uint64) string {
	return `{"zones":` + strconv.Itoa(zones) + `,"epoch":` + strconv.FormatUint(epoch, 10) +
		`,"rateLimitKeys":` + strconv.Itoa(rateLimitKeys) + `,"eventsSent":` + strconv.FormatUint(sent, 10) +
		`,"eventsDropped":` + strconv.FormatUint(dropped, 10) + `}`
}
