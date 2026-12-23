# e-edge (edge plane)

`waf-edge` — the mitigation engine. Takes real traffic, evaluates each request against its zone's
rules, and blocks / challenges / logs / passes it through to the customer's origin.

This is the part of the product that actually protects a site. Everything else configures it.

## Deliberately not built on `metap`

Nothing from `metap`'s platform (metadata, CRUD, permission, DB access) appears anywhere in this
tree, and that is a design decision rather than an omission (`../docs/management/04-architecture-boundary.md`): a metadata-driven CRUD platform is
the right tool for config that changes shape as the business learns, and the wrong tool for a
fixed-shape, high-volume, latency-sensitive request path. It also means an edge node has no way to
reach the portal's database or schema even by accident.

The one exception, since 2026-11-07: `metap`'s `pkg/kit/*` — standard-library-only utilities
(env parsing, signal handling, HTTP serve/client) with no platform knowledge. `go/.golangci.yml`
(depguard, run in CI) rejects any other `github.com/metap-org/metap/...` import.

What it *is*: a plain hyper 1.x server, an `ArcSwap` snapshot of compiled rules, and a short
dependency list.

## How it gets its configuration

It reads Redis keys that `../c-config-distributor` writes, and nothing else. It never calls
the `m-*` services.

- The snapshot lives in memory; **a request never touches Redis**.
- Request bodies are buffered up to `MAX_REQUEST_BODY_BYTES` (default 10 MiB); a larger body is answered `413` without reaching the origin. The server applies read-header/read/idle timeouts and recovers a handler panic as a logged 500.
- `SCANNER_BYPASS_KEYS` (danh sách, mặc định trống): khoá mà máy quét của sản phẩm (`c-scanner`) dùng để ký request.
  - Request mang header `X-Waf-Scanner` hợp lệ cho đúng host thì được chuyển thẳng tới origin: không qua luật, không qua
    Under Attack, không ghi event.
  - Header này luôn bị xoá trước khi tới origin.
  - Định dạng và cách đổi khoá: `contracts/scannerpass/README.md`.
- `REPORT_URL` (mặc định trống): endpoint `/ingest/reports` của control plane.
  - Khi đặt biến này, trang chặn có form "Báo chặn nhầm" (UC-61). Form mang một token edge ký bằng `CLEARANCE_SECRET`, gồm zone,
    IP khách, Ray ID và path đã che, hết hạn sau 1 giờ.
  - Chỉ chính khách đó, từ cùng địa chỉ, gửi được. Mỗi địa chỉ gửi tối đa 2 báo cáo mỗi 5 phút.
  - Edge chuyển báo cáo cho control plane, kèm `INGEST_TOKEN`.
  - Mỗi security event mang `rayId`: chính mã khách đã thấy trên trang chặn.
- `STATUS_URL` (mặc định `http://localhost:4100/ingest/status`, để trống thì tắt): cứ `STATUS_INTERVAL_SECONDS` (mặc định 30)
  node gửi control plane phiên bản cấu hình nó đang chạy cho từng zone, kèm `INGEST_TOKEN` (UC-47). `NODE_ID` (mặc định
  hostname) là tên node trong báo cáo; mỗi node một tên riêng.
- `X-Waf-Origin-Auth` (ADR-0051): edge luôn xoá header này nếu client gửi tới, rồi gắn bí mật khoá origin của zone khi rule-set
  có `originAuth` (schema 5). Origin đã khoá từ chối request không mang đúng bí mật.
- Chế độ (ADR-0053): DDoS policy và IP list chặn ngay khi zone `active`, kể cả `monitor`. Firewall rule của khách chỉ chặn khi zone
  `enforce` và rule không `logOnly` (schema 6); nếu không, request đi tiếp tới origin và event vẫn ghi hành động lẽ ra, kèm
  `enforced: false`.
- A refresh ticker (`REFRESH_INTERVAL_SECONDS`, default 10s — this value *is* the 10-30s
  config-propagation SLA in the architecture doc) checks each zone's `configVersion` and
  re-fetches only what changed.
- If Redis is down, a payload fails to parse, or the schema is newer than this build, **the last
  good snapshot keeps serving**. A config-distribution problem degrades to staleness, never to an
  outage and never to an unprotected zone.

## Challenge

A `challenge` verdict (a rule, a DDoS policy, or Under Attack mode) answers with a proof-of-work
page; the clearance cookie is handed out only for a solved puzzle. `CHALLENGE_DIFFICULTY` (default
16 bits, 8 to 24) sets the work, `CLEARANCE_TTL_SECONDS` how long a clearance lasts. **A fleet of
more than one node must share `CLEARANCE_SECRET`**, or a visitor who reaches another node is
challenged again and again. It makes a client spend CPU; it does not prove a human. Design and
limits: `../docs/delivery/management/04-under-attack.md`.

## Request path

```
request → Host → zone snapshot (in-memory, no I/O)
        → Under Attack mode: no clearance and not on an IP access list → challenge
        → evaluate: IP access lists, rules by priority (first match wins), then DDoS budget
        → block / challenge / log
        → allowed: proxy to origin
        → non-allow: queue a SecurityEvent (never blocking)
```

Monitor mode is applied at the very end: the decision still records what *would* have happened,
and the request is passed through. That is what makes monitor mode useful rather than just "off".

**Path trong telemetry được che** (BR-44, `telemetry/maskpath.go`): email, UUID, dãy số dài, token và khoá nhận ra
được bị thay bằng `{email}`, `{uuid}`, `{number}`, `{token}` trước khi rời edge, nên lọc event theo path là lọc trên
path đã che. Rule và origin vẫn nhận path gốc. Đây là nhận diện theo hình dạng, không bảo đảm bắt hết.

## Telemetry goes up through `control-plane`

`POST` batches to `control-plane`'s ingest endpoint, never straight into `management-plane`. This
resolves the open question in `04-architecture-boundary.md` in favour of its option 2 — the one
that doc already leaned toward, because it keeps the "the edge never talks to `management-plane`" rule
intact and keeps N edge nodes' worth of small writes off the portal's database.

Events are queued with `try_send` and **dropped when the buffer is full**. Losing some evidence
during a flood is strictly better than letting the flood through because the edge was busy
reporting it.

## Limits, stated up front

Each of these is a real gap, not a rough edge that will quietly work out:

- **HTTP only** — TLS termination belongs in front of this node. The visitor's scheme is read from
  `X-Forwarded-Proto`, believed only from `TRUSTED_PROXIES`; it drives a zone's HSTS header and
  HTTPS redirect and is passed to the origin. The origin is reached as the rule-set says (scheme,
  port, Host header, certificate checked or not; ADR-0056).
- **Buffered request bodies**, not streamed. Fine for a mitigation demo, wrong for large uploads.
- **No origin health checking or failover.** One origin per zone, and if it is down the visitor
  gets a 502 page.
- **No GeoIP database.** Country rules never match unless something upstream resolves the country
  into `GEO_COUNTRY_HEADER`.
- **Rate limiting is per-node**, so a fleet of N nodes gives an effective budget of roughly N× the
  configured one. Exactness would cost a Redis round trip per request.
- **The challenge is demo-grade** — it proves the client runs JS and honours cookies, nothing
  more. Bot management proper is v2 (`../docs/management/01-product-vision.md`).
- **`CLIENT_IP_HEADER` is unset by default.** Trusting a client-supplied IP header by default
  would let anyone spoof past every IP rule and rate limit in the product. Setting it also needs
  `TRUSTED_PROXIES` (the node refuses to start otherwise), and the header is believed only from
  those addresses. `X-Forwarded-For` is read from the right, past the trusted proxies, so what a
  caller puts at the front of the list is never used.
- **A zone behind the customer's own CDN** (`clientIp` in its rule-set, ADR-0054) is resolved after
  that: when the address that connected is in the zone's CDN ranges, the zone's header names the
  client (`X-Forwarded-For` again read from the right, past this node's proxies and the CDN's).
  Otherwise the connecting address is the client, or, with `cdnOnly`, the request is refused (403
  and a `cdnOnly` event). The ranges are parsed once when the rule-set loads; a zone whose ranges
  do not parse keeps its previous rule-set.

## Running it

```bash
cp .env.example .env
go build -o waf-edge ./cmd/waf-edge && ./waf-edge   # from e-edge/
curl -H 'Host: shop.example.com' http://localhost:8080/
curl http://localhost:8080/__edge/health
```

Needs `../c-config-distributor` to have published at least one zone into Redis first — a node with no
rule-sets answers every request with `421 Misdirected Request`, which is the correct answer for a
hostname it has no configuration for.

## Status

**Written 2026-09-04, never compiled or run.** The project owner asked for code without
build/test in that session. Treat it as a draft to verify.
