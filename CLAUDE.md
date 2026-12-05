# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this repo is

`metap-demo-waf` is a demo **WAAP** (Web Application & API Protection, Cloudflare-style) product.

## Current state (2026-12)

Go is the only implementation. The details of how it got here (Rust removal, tenants removed, one management service, REST only) are in
`../metap-docs/docs/history/claude-md-waap-2026-12.md`; an older mention of `management-plane/`, `zones-service`, `api-gateway`, GraphQL,
gRPC, `OPERATOR_TENANT_ID`, `tenant_id`, `metadata.*`/`control.*` or `waf.waf_*` in the docs is history.

- **Modules.** The `m-*` and `c-*` services share one module at the repo root, `github.com/metap-org/waap` (`replace
  github.com/metap-org/metap => ../metap`; `go build ./...`, `go test ./...` from the root). `e-edge` and `a-api` are their own modules and may
  import only `github.com/metap-org/metap/pkg/kit/*` (depguard). A new service is a new `<prefix>-<name>/` directory
  (`m-` management, `c-` control, `e-` edge, `a-` analytics), never a sub-folder.
- **Management is one service**, `m-management/cmd/management-service` (port 3000, the only JWKS token issuer). Its domains are packages
  of `m-management/`: `zones`, `scanning`, `alerting`, `billing`, `analytics`; they call each other in process. `zones/rules/` is standard
  library only, `*/entities/` only declares (both enforced by `.golangci.yml`). The portal (`m-web`, nginx, `API_URL`) talks to it directly.
  Layout and conventions: `docs/architecture/08-cross-cutting/20-code-structure-standard.md`, `21-metap-vs-app-map.md`.
- **No tenants.** One database, one constant tenant id (`model.SingleTenantID`, `app.Options.SingleDatabase`); the tenant is only a routing
  key still carried in tokens, the rule-set contract (`tenantId`) and a-api's read-token claim. Customers are accounts (`waf.accounts`;
  `waf.subscriptions` and `waf.plan_change_requests` carry `accountId`); plans are global rows; the **operator** is the system-wide `admin`
  role (an `admin` inside one account is that account's admin only); plan limits turn on with `PLANS_ENFORCED=true`. No table has a
  `tenant_id` column. Entities declare a bare `TableName` (`waf_zones`, in the connection's current schema); platform tables are `meta_*`.
- **REST only.** Records are `/api/{entity}`; declared actions are `POST /api/{entity}[/{id}]/actions/{action}`. Siblings and the
  control plane reach management through `metap`'s `recordclient` (`SCANNING_URL`, `ALERTING_URL`, `ZONES_URL`). `POST
  /internal/scan-jobs/{id}/findings` (scanner callback) and `/ingest/events` (edge to control) are plain routes. Callers' addresses come
  from `httpx.ClientIP` with `trusted_proxies` (nginx overwrites `X-Forwarded-For`); see `../metap/CLAUDE.md`, "Who is calling".
- **Configuration** is a YAML file (`CONFIG_FILE`, `m-deploy/config/management*.yaml`, loaded by `metap/pkg/config`) with the environment
  overriding it; each key is the env var it replaces (`smtp.host` = `SMTP_HOST`). `e-edge` and `a-api` read env only.
- **The edge compares a `configVersion`** that the distributor computes as a hash of the compiled rule-set (`ruleset.ContentVersion`);
  `Zone.configVersion` in management is unused.
- **Telemetry lives in a-api, not management.** The edge batches to control, control batches into `analytics-api` (ClickHouse, 30-day
  TTL). Management reads it with a short-lived read token it signs (audience `waap-analytics`, 60 s, claims `zoneAccess` and `zones`) and
  serves `waf.security_events` as a read-only read model (`m-analytics.Backend` as an `app.Options.ExternalEntities` entry).
- **Dev stand-ins** (DNS, SMTP) are the sibling `mockhub` repo (`../../../mockhub` from `m-deploy/`) run on the host (`m-deploy/README.md`); none live here.

## Repo structure: 4 planes, 4 deploy cycles

The repo follows the four planes of ADR-0001 (Management, Control, Edge, Analytics), each its own codebase and deploy cycle with a hard
boundary. Do not blur them.

| Directory | Role |
|---|---|
| `m-management/` `m-web/` `m-deploy/` | Business portal, source of truth: zone, DDoS policy, firewall rule, scan, incident, alert, billing. Built on `metap`: CRUD, workflow, permission, declared actions |
| `m-bootstrap/` | One-shot first-run bootstrap: the personas (`security_analyst`, `developer`, `viewer`) as `bootstrap.Submit` grants and `cmd/waf-bootstrap` (`app.BootstrapMain`). Additive and re-runnable; initial users in a `BOOTSTRAP_FILE` overlay, passwords from env vars named by `secretRef`. The operator is created with `dev-tools create-user` + `seed-admin` |
| `c-config-distributor/` | Headless worker (`waf-config-distributor`): subscribes to management's outbox events (fast path), runs a periodic full resync (the convergence guarantee), ingests edge telemetry, compiles a per-zone rule-set into Redis/DragonflyDB. The Redis contract is pinned by `contracts/ruleset/` golden files |
| `e-edge/` | `waf-edge`, the mitigation engine: an `atomic` rule snapshot (a request never touches Redis), DDoS budget, priority-ordered rules, block/challenge/log, proxy to origin. Not built on `metap`; kit only |
| `a-api/` | `analytics-api`: security-event ingest, ClickHouse storage with TTL, a structured query API (allowlisted filters, keyset cursor, aggregate), zone-level read limits through `scope.Scope`. Not built on `metap`; kit only |

Key rule: **`e-edge` never talks to management.** It reads only what control computed into Redis.

```
management (zone, DDoS policy or firewall rule changed in the portal)
  -> metap outbox (same transaction as the write) -> outbox-publisher -> RabbitMQ
  -> control subscribes, compiles a per-zone rule-set, writes it to Redis/DragonflyDB
  -> edge reads Redis directly (many edge nodes share one key)
```

**Declared actions** (`RegisterActions` in each domain): `verifyDns`/`testOrigin`/`syncConfigState` (waf.zones), `verifyDns`
(waf.domains), `run` (waf.scan_jobs), `test`/`evaluate` (waf.alert_policies), `correlate` (waf.incidents), `enableUnderAttack`/
`disableUnderAttack`, change-request actions. Each declares `Requires`, `Roles` or `AnyMember`.

**Shared names live in `model/`:** entity names (`model.Zones`), field names (`model.FieldZoneID`, `model/fields.go`), workflow states and
transition actions (`model/workflow.go`), action names (`model.ActionVerifyDNS`) and product error codes (`model.go`). Never retype
`"waf.zones"` or `"zoneId"`; a struct tag (`json:"zoneId"`) stays a tag. Timestamps, headers, media types and log keys come from metap's
`pkg/kit/standard`, error codes from `pkg/kit/errcode`.

## Domain model (business-level, not yet `EntityDefinition` code)

`docs/management/02-domain-model.md` has full field-level detail. Summary of the entity graph:

```
Account (waf.accounts; waap has no tenants)
  └─ Zone (protected site/domain; status: pending→active→paused→(active); terminal: suspended)
       ├─ DdosPolicy (0..1 active at a time)
       ├─ FirewallRule (0..N — shared rule engine for WAF custom rules/rate-limit/IP-geo firewall;
       │    ordered by priority, first match wins)
       ├─ ScanJob (0..N, schedule via metap-cron cron expression)
       │    └─ ScanFinding (0..N; remediationStatus workflow: open→confirmed→fixed / falsePositive / accepted)
       ├─ SecurityEvent (0..N — high volume, written by edge-plane)
       └─ Incident (0..N — correlates SecurityEvents; status: open→acknowledged→mitigating→resolved,
            a metap-workflow EntityWorkflow)
AlertPolicy (global, watches N zones)
  └─ AlertNotification (delivery log, sent/failed)
```


## Schema-drift lessons (kept short; the full log is in the history file)

The 2026-09 move to table-per-entity found nine real faults in `metap`'s reconciler and CRUD layer; all were fixed in `metap`, none worked
around here. Three rules came out of them and still hold: (1) a ledger that says "done" is not proof: `introspect()` re-derives sync
triggers, indexes and constraints from `pg_catalog` every run; (2) a unique field is a **partial** unique index (`WHERE deleted = false`),
and a `Generated` column needs its sync trigger present; (3) before moving a table that has had real traffic, count its rows per tenant
with a direct query, never from a doc, and keep the old table until the copy is checked (a pass that skipped this lost 25 rows for a
while). Schema now changes only through reviewed migrations (see Working conventions), never at boot.

## v1 scope

Four pillars only — treat anything else as out of scope unless the user says otherwise:
1. **DDoS L7 Protection** (policy per Zone: threshold/sensitivity/action)
2. **WAF / Firewall Rules** (one shared match-condition→action engine for WAF custom rules, rate
   limiting, and IP/geo firewall — deliberately not three separate features)
3. **Vulnerability Scanning** (scheduled/manual scan jobs → findings → remediation tracking)
4. **Analytics + Alerting + Incident management** (required to make the other three pillars provable)

Explicitly out of v1 (documented so it isn't forgotten, not "never"): Bot management, API schema
validation/discovery, managed WAF ruleset (OWASP CRS-style), TLS/certificate management, Page
Shield, Attack Surface Management, L3/L4 DDoS.

## Personas / RBAC

Reuses `metap`'s existing RBAC matrix + ABAC condition builder — no new permission engine, just new
action sets for these entities. Roles: the operator (system-wide `admin`), an account's admin (`admin`
held inside that account), Security Analyst/SOC (handles Incidents/SecurityEvents, edits rules, can't delete
Zone), Developer (owns ScanFinding remediation only, no DdosPolicy/FirewallRule access), Viewer
(read-only Analytics/Incident).

## Working conventions

- **A service never changes the schema when it boots (2026-11-28, `../metap-docs/docs/migrations.md`, roadmap 126).** Entity
  tables come from `m-management/migrations/` (generated with `management-service migrate generate <name>`, reviewed and
  committed with `schema.snapshot.json`; applied files never change), applied with `migrate up`; `analytics-api` has its own
  in `a-api/migrations/`. A database that lacks anything stops the boot. An entity change without its migration fails
  `TestTheMigrationsCoverTheEntities`. Every statement below about services reconciling or migrating at boot is history.

- **Entity values are native typed columns, no `data jsonb` (2026-11-14, `../metap-docs/docs/roadmap/106-native-entity-columns-no-data-jsonb.md`).**
  All 9 management-plane entities plus `waf.security_events` compile under it unchanged (checked). An existing
  table that still has the `data` column is **refused at service boot** (`reconciler.ErrLegacyDataColumn`) until it is
  migrated, so move every table before deploying the new `metap`: snapshot the DB, then per entity
  `dev-tools migrate-to-native-columns <tenantId> <entity.json> <table> --all-tenants` (these tables are shared by
  tenants, `Schema` strategy; `<tenantId>` is only the progress-ledger key, use the platform sentinel), check the report,
  then re-run with `--drop-data`. Read-back differences to expect in tests/portal: `datetime` as `+00:00` not `Z`, `money`
  with 4 decimals. Not yet run against the real dev DB (no copy available in the session that built this).
- **Merge PR: luôn dùng squash merge** (chủ dự án, 2026-11-13), không dùng merge commit hay rebase merge, để `master` mỗi PR chỉ còn 1 commit. Chỉ merge khi người dùng nói "merge" và CI xanh hết. Một nhánh làm việc đã squash vào `master` thì dựng lại từ `master`; nếu không push ghi đè được thì gộp nhánh cũ bằng `merge -s ours` (PR sẽ hiện nhiều commit nhưng squash gộp lại).
- **HTTP baseline (2026-11-14, audit P0):** every listener uses `metap`'s `pkg/kit/httpx` — `Serve`/`ServeContext` (server timeouts), `DecodeJSON`/`DecodeJSONBody` (bounded body, 413), `WriteJSON`/`WriteError` (the one `{"error":{code,message}}` shape), `Recover`, `SecretEqual` (constant-time shared secret), `BearerToken` — never a local `writeJSON`, a hand-rolled `ConstantTimeCompare`, or `json.NewDecoder(r.Body)` on its own. The edge buffers request bodies up to `MAX_REQUEST_BODY_BYTES` (default 10 MiB, 413 beyond) and gives the origin 30s to send headers. `devtools/` is left alone (separate modules, no `metap` dependency).
- Three independent Cargo workspaces, one per plane — never one workspace spanning them, since a
  shared workspace would mean a portal change rebuilds and redeploys the edge. `cargo
  build/test/clippy --workspace` from the repo root (m-* and c-* services), `e-edge/` or `a-api/`
  separately; `pnpm dev`/`tsc -b`/`oxlint` from `m-web`.
- `e-edge/` and `a-api/` may import **only `github.com/metap-org/metap/pkg/kit/*`** from `metap` —
  standard-library-only utilities (`kit/env`, `kit/shutdown`, `kit/httpx`) with no
  metadata/CRUD/permission/DB knowledge, enforced by depguard (`e-edge/.golangci.yml`, `a-api/.golangci.yml`, run
  in CI). This replaced the earlier "never gain a `metap` dependency" rule on 2026-11-07 (project
  owner's call: non-management-plane Go code was re-writing env/shutdown/serve helpers from
  scratch). The rule's purpose is unchanged — the edge is not metadata-driven, and a portal
  change never forces an edge redeploy (kit is a pinned dependency, not shared runtime state).
  If something there needs any *other* `metap` package, that is still the signal the work
  belongs in `control-plane` instead. Missing a general-purpose helper? Add it to `metap`'s
  `pkg/kit` (stdlib-only, that repo's own depguard rule) rather than re-implementing it here.
- **control-plane seams** (`c-config-distributor/ports`): `ConfigSource` (management-plane reads),
  `EventSink` (telemetry writes), `RuleSink` (Redis rule-sets) — `sync`/`resync`/`subscribe`/
  `ingest` take these, and `ports/portsmock` (mockery) makes the pipeline unit-testable without a
  live management-plane or Redis. **The control-plane → edge-plane Redis format is pinned by golden
  files in `contracts/ruleset/`** (producer test in `c-config-distributor/ruleset`, consumer test in
  `e-edge/ruleset`); see that directory's README before changing either `ruleset`
  package.
- **Integration tests** (anything needing real Postgres) carry `//go:build integration` and use
  `metap`'s `pkg/testkit` (a fresh migrated database per test; fails, never skips, when Postgres
  is unreachable): `go test -tags integration ./...` from the repo root, with
  `docker compose up -d postgres` running in `../metap` (testkit defaults to its
  `localhost:5433`; override with `METAP_TEST_DATABASE_URL`). Plain `go test ./...` is unit-only.
- **Phases 70/71 (2026-09-03) and 72 (2026-09-04) landed unverified on purpose, then got a
  dedicated build/test/verify pass the same day (2026-09-04).** `cargo build`/`clippy --all-targets
  -- -D warnings`/`test --workspace` are clean across all 3 Rust workspaces (`management-plane`,
  `control-plane`, `edge-plane`); `management-plane/web` passes `tsc -b`/`oxlint`/`prettier --check`/a
  real `vite build`. That pass found and fixed real bugs — 48 TypeScript errors (every `toast()`
  call site used a shape the design system doesn't have), a clippy error, 6 dead-code warnings —
  and added 80 unit tests for the previously-untested pure logic (`aggregate` SQL planning,
  `compile.rs`'s zone/rule compilation, `evaluate.rs`'s mitigation decision, the rate limiter, the
  clearance cookie).
- **A second pass the same day (2026-09-04) ran the 3 `management-plane` services' own e2e tests against
  a real Postgres for the first time.** Docker Hub image pulls are blocked in this environment by
  an org network policy (403 at the proxy's CONNECT layer, confirmed via `/__agentproxy/status` —
  not retried/bypassed, per that proxy's own instructions), so a native (apt-installed, non-Docker)
  Postgres/RabbitMQ stood in for `docker compose up -d postgres rabbitmq`, matched to that file's
  own `metap`/`metap` credential convention. `zones-service`/`scanning-service`/`alerting-service`'s
  `http_server.rs` `#[ignore]` e2e test (`cargo test -p <service> --test http_server -- --ignored`)
  found and fixed a real bug in all 3: the test minted a JWT and called `POST /api/test.tasks`
  without ever seeding a `user_roles` row for that user, so `PermissionService::check_action`'s
  deny-by-default entity-level check (no matching policy → forbidden) correctly rejected it —
  `201` expected, `403` actual. `metap-http`'s own canonical `http_server.rs` (the template this
  was copied from) seeds `INSERT INTO user_roles (..., 'admin')` before minting its token; this
  repo's copy had dropped that line. Fixed identically in all 3 (seed + matching teardown); all 3
  now pass against live Postgres. `metap` core's own `cargo test --workspace -- --ignored` (run
  the same session, same native Postgres/RabbitMQ) is green across dozens of test files — strong
  evidence the platform primitives Phase 70-72 build on are sound beyond unit-test level. **The gap
  this paragraph used to name — no live-infra e2e proof for `control-plane`/`edge-plane`, no
  end-to-end proof a portal rule change reaches the edge — was closed 2026-09-27**
  (`../metap-docs/docs/roadmap/98-control-edge-live-e2e-proof.md`), see that phase doc and the
  top-of-file summary above for what it found and fixed along the way (2 real, previously-unnoticed
  build/runtime breaks in this exact pipeline, not just the missing proof itself).
  Full detail on all 3 passes (what shipped unverified, what the first verify pass then found, and
  what this live-Postgres pass found) is in the "Xác minh" / "Đã verify" sections of
  `../metap-docs/docs/roadmap/70-aggregate-api.md`, `71-waf-admin-portal.md`, and
  `72-control-edge-planes.md`.
- **Every declared action says who may run it** (2026-11-28): `Requires` (an entity permission),
  `Roles`, or `AnyMember` on purpose; `metap` refuses an action that says none. `Requires: "read"` is
  for actions whose writes go through records (permission is checked there); anything that reaches
  the network or changes a record by itself needs the matching write permission. One exception:
  `enableUnderAttack`/`disableUnderAttack`, whose handler requires the right to change the zone's firewall rules.
- **Change requests** (2026-11-28, `docs/delivery/management/03-change-requests.md`): an account's `changeControl`
  (`off` default, `review`, `fourEyes`) decides whether its zones' rules may be written directly. A check is the
  operations applied in a `Step` and rolled back. `waf.change_requests` rows are written only by their actions.
  Server code that must write policy under control marks its context with `guard.Publishing`; the doc lists what
  is not gated yet. Global rules, zone traffic settings and rollback targets are gated. Guard order in `guard/backend.go` is innermost first.
- **Under Attack mode** (2026-11-29, `docs/delivery/management/04-under-attack.md`): `waf.zones.underAttackUntil`
  is written only by `enableUnderAttack`/`disableUnderAttack` (emergency channel: no change request). The edge gate
  runs after IP access lists and never replaces rule evaluation. A `challenge` hands out a clearance only for a
  solved proof of work. Rule-set schema is 4: deploy the edge before the control plane.
- **What a client may not write** (`zones/guard/ownership.go`): `hasConfig` and the ownership proof.
  Apex grouping uses the Public Suffix List (`zones/rules/apexdomain.go`); the HTTP-file proof is
  read from the apex only. `e-edge` believes `CLIENT_IP_HEADER` only from `TRUSTED_PROXIES`.
  Session cookies are `Secure` unless `COOKIE_SECURE=false` (dev config only).
- Docs are the spec. If an implementation choice isn't settled in `docs/management/`, don't invent
  one silently — it's likely one of the explicitly-flagged open questions above.
- **Current state (2026-11-08): single JWKS issuer.** `zones-service` is the only service holding a
  signing key (`JWKS_KEYS_DIR` → `metap`'s `jwks.LoadKeyDir`: `<kid>.key` files + `signing-kid`);
  it signs every token (EdDSA, `kid` header) and publishes `/.well-known/jwks.json`.
  `scanning-service` and `alerting-service` verify via `JWKS_URL` and hold
  no private key — their `/auth/login` answers `501 not_token_issuer` (checked before the
  password), so every login (portal, control-plane) goes to `:3000` (the api-gateway routes
  `/auth/` there). Cross-service calls forward the caller's own token
  (`RequestContext.ForwardedBearerToken`, set by `metap`'s HTTP auth) —
  `GuardedZonesBackend` no longer mints a token, and refuses a zone delete (503) when there is no
  caller token to forward. Rotation is live, no restart (issuer re-reads the key dir; verifiers
  refetch on an unknown kid and on a timer) — verified end to end on the compose stack: publish,
  promote, retire, with an old-key token rejected by all 3 services after retirement. RSA
  (`AUTH_JWT_PUBLIC_KEY_PATH`) is only a cutover fallback for kid-less tokens; the compose files no
  longer set it. Keys live in `m-deploy/keys/` (gitignored, and excluded from the image build
  by `m-deploy/Dockerfile.dockerignore`) and are mounted at runtime. Recipe and rotation steps:
  `m-deploy/README.md` "Token: một issuer duy nhất".
- **(History) Auth moved from a shared static RSA keypair to `metap-jwks` (Ed25519, 2026-09-04).** The 3
  `management-plane` services + `graphql-gateway` used to share 1 `dev-jwt-private.pem` file (copied
  into every container) for both mint and verify. They now default to a `metap-jwks` trust root
  instead — `zones-service` publishes `/.well-known/jwks.json`, every service (including
  `zones-service` itself) verifies via `JWKS_URL`, and `graphql-gateway` verifies the same way
  (no private key file needed there at all now). This was additive/opt-in work in `metap` core
  (`metap-http::AppState.token_verifier`/`token_signer`, `metap-jwks::{TokenVerifier,
  TokenSigner}`, `dev-tools gen-jwks-key`) — `metap-demo-crm`/`metap-demo-jira`/`metap-lowcode`
  are unaffected, verified by building them unchanged. **Scope deliberately stopped short of a
  single-issuer topology**: all 3 services still hold the same private key locally (mint
  themselves), matching the old RSA topology's blast radius — only rotation got safer (`JwksKeyStore`'s
  3-step add/promote/retire), not the "1 process holds the only private key" property JWKS
  otherwise enables. See `m-deploy/README.md`'s GraphQL gateway section for the auth-flow
  detail and the 3 services' own `.env.example` for the exact env vars
  (`JWKS_PRIVATE_KEY_PATH`/`JWKS_KID_PATH`/`JWKS_URL`). RSA (`AUTH_JWT_PUBLIC_KEY_PATH`/
  `AUTH_JWT_PRIVATE_KEY_PATH`, `dev-tools gen-keys`) still works as an explicit fallback if the
  JWKS env vars are unset.
