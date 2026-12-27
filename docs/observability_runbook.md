# Observability Runbook

This runbook captures the baseline commands and queries used to validate the
local LGTM setup (Loki, Grafana, Tempo, Prometheus(Mimir too if needed)).

## Prerequisites

- App running locally on `http://localhost:3000`
- LGTM stack running (`make docker/up`)
- Grafana available on `http://localhost:3080` (override with `GRAFANA_PORT`)

## Local Dashboard

`make docker/up` provisions the `Miconsul Overview` dashboard into the
`Miconsul` folder at `http://localhost:3080/d/miconsul-overview`. The
definition lives in `observability/grafana/dashboards/miconsul_overview.json`
and is mounted read-only, so edit the JSON and recreate the `lgtm` service
(`docker compose up -d lgtm`) to apply a change.

Sections: overview stats, HTTP RED by route and status, query span rates and
the connection pool, internal spans, logs (errors, panics, slow queries),
slow and failing traces, and the OpenTelemetry Collector pipeline.

The `Rate window` variable defaults to `5m`. The app exports metrics every
60 seconds, so a window under 2 minutes shows no rate.

## Health Probe Monitoring Profile (Uptime Kuma)

Use HTTP(s) monitors with follow-redirects disabled and response status checks
enabled.

- `/livez`
  - interval: `30s`
  - timeout: `5s`
  - retries: `2`
  - intent: process uptime and HTTP serving path
- `/readyz`
  - interval: `45s`
  - timeout: `5s`
  - retries: `3`
  - intent: traffic readiness (includes DB query path)
- `/startupz` (optional)
  - interval: `2m`
  - timeout: `5s`
  - retries: `1`
  - intent: post-restart bootstrap confirmation

Alert routing labels:

- `probe=livez` for uptime incidents
- `probe=readyz` for dependency/service health incidents
- `probe=startupz` for restart/bootstrap incidents

Suggested trigger conditions:

- `readyz`: alert on 3 consecutive failures
- `livez`: alert on any failure sustained for 1-2 checks

## Local Probe Verification

Run focused probe tests:

```bash
go test ./internal/server -run 'Test(LivenessReadinessStartupProbes|ReadinessProbeFailsWhenDatabaseClosed|ReadinessProbeFailsWhenDatabaseIsLockedBeyondProbeTimeout)'
```

What these scenarios validate:

- startup/restart path: startup probe transitions to healthy after grace period
- DB down path: readiness fails when the DB handle is closed
- slow/blocked DB path: readiness fails while DB is lock-blocked beyond probe timeout

## Admin Health Details Contract

Internal diagnostics endpoint:

- `GET /api/admin/health` (admin-only)

The same data renders as pages for admins in the browser: `/admin/health` (probes, dependency checks and boot timings, refreshed every 10 seconds) and `/admin/runtime` (uptime, goroutines and memory, refreshed every 5 seconds), both linked from `/admin`. The runtime JSON is `GET /api/admin/runtime`.

Contract guarantees:

- always returns the same JSON keys (stable schema)
- avoids `null` values
- timestamps are RFC3339 UTC strings; empty string means unavailable

Response keys:

- `status`
- `started_at`
- `ready_at`
- `bootstrap_duration_ms`
- `uptime_seconds`
- `version`
- `environment`
- `checks.livez`
- `checks.readyz`
- `checks.startupz`
- `checks.dependencies`: one entry per external dependency the app registered, each with `ok`, `latency_ms` and, when it fails, `error`. Today that's `logto` when Logto is configured: it fetches Logto's OIDC discovery document with a 2s timeout. A failing dependency makes `status` `degraded` and the response 503; `/readyz` doesn't include dependencies.

## Troubleshooting: `readyz` Fails While `livez` Passes

Interpretation:

- the process is up (`/livez`), but dependency-readiness path is degraded (`/readyz`)
- in this app, `/readyz` includes a DB round-trip (`SELECT 1`), so DB availability/latency/lock pressure is the first suspect

Quick triage:

```bash
curl -sS -o /dev/null -w "livez:%{http_code}\n" http://localhost:3000/livez
curl -sS -o /dev/null -w "readyz:%{http_code}\n" http://localhost:3000/readyz
# /api/admin/health is admin-only. Sign-in is Logto only in production, so there is no
# API token: sign in as an admin in a browser and copy the session_id cookie from
# devtools (it is HttpOnly, so scripts can't read it).
curl -sS http://localhost:3000/api/admin/health -H "Cookie: session_id=<ADMIN_SESSION_ID>" | jq
```

What to check next:

- logs: filter `event=http_request` with `route=/readyz` and inspect `status`, `duration_ms`, and `error`
- DB health: verify DB file/path permissions, lock contention, and recent migration activity
- startup baseline: inspect `event=server_startup` and compare `bootstrap_duration_ms` against normal deploys

Recovery actions:

- if DB is unavailable or locked, restore DB availability first; app restart alone may not fix root cause
- if DB recovered but readiness still fails, restart app and re-check `/readyz` and `/api/admin/health`
- escalate when `/readyz` remains failing for 3+ checks or latency remains elevated after dependency recovery

## Telemetry Configuration

The app emits traces, metrics, and logs through OpenTelemetry when OTLP is
configured.

Core environment variables:

- `OTEL_EXPORTER_OTLP_ENDPOINT` (required to enable OTLP export)
- `OTEL_EXPORTER_OTLP_INSECURE` (set to `true` for a collector without TLS, such as the local docker stack or LGTM on Coolify; nothing is inferred from the host name)
- `OTEL_SERVICE_NAME` (defaults to `miconsul`)
- `OTEL_TRACER_SERVER` (defaults to `miconsul.server`)
- `OTEL_TRACER_AUTH` (defaults to `miconsul.auth`)

Without `OTEL_EXPORTER_OTLP_ENDPOINT`, the trace, metric, and log providers are
no-ops outside production: app behavior is unchanged but nothing is exported.
In production (`APP_ENV=production`) the endpoint is required and startup fails
without it. If the collector is unreachable at runtime, the app keeps serving and
OTel logs export errors to stderr.

## Signals Emitted by App

- HTTP metrics: the OpenTelemetry semconv `http.server.request.duration`
  histogram (plus request/response body size and active requests), recorded
  by the Fiber OTEL middleware and pushed over OTLP. Prometheus stores it as
  `http_server_request_duration_seconds_*`. There is no `/metrics` scrape
  endpoint.
- HTTP logs (`event=http_request`): emitted by request logging middleware.
- DB metrics: the OpenTelemetry semconv `db.client.operation.duration`
  histogram (by operation and table), `db.client.connection.count` and
  `db.client.connection.limit`, plus `ant.pool.waits` and `ant.pool.wait_time`,
  recorded by Ant's `contrib/otel`. Prometheus stores them as
  `db_client_operation_duration_seconds_*`, `db_client_connection_count`,
  `db_client_connection_limit`, `ant_pool_waits_total` and
  `ant_pool_wait_time_seconds_total`.
- DB logs (`scope_name=github.com/skudra-go/ant/contrib/otel`): one record per statement from Ant's
  logger, without values. The body is `ant: statement` (DEBUG),
  `ant: slow statement` (WARN, 150 ms or more) or `ant: statement failed`
  (ERROR).
- Traces: emitted by Fiber OTEL middleware and service spans.

Useful log fields for correlation:

- `trace_id`
- `route`
- `status`
- `duration_ms` (HTTP)
- `sql`, `duration` (nanoseconds), `rows` and `error` (DB)

## Traffic Generation

Use steady synthetic traffic for dashboards:

```bash
make obs/load/light
make obs/load/medium
make obs/load/heavy
```

Run an authenticated benchmark load test:

```bash
make load/test
```

## Quick Query Pack

After 1-2 minutes of smoke traffic, these three queries should return data.

- Metrics (Prometheus):

```promql
sum(rate(http_server_request_duration_seconds_count{job="miconsul"}[5m]))
```

Expected result: non-empty series, typically `> 0` after `make obs/load/light`
for ~2 minutes.

- Logs (Loki):

```logql
{service_name="miconsul"} | event=`http_request`
```

Expected result: recent `http_request` log lines within the last 2-5 minutes
after smoke traffic starts.

- Traces (Tempo):

```traceql
{ resource.service.name = "miconsul" }
```

Expected result: at least one trace for `miconsul` in the selected time range
after smoke traffic starts.

## Metrics Queries (Prometheus)

All examples assume `job="miconsul"`.

Request counts come from the histogram's `_count` series. Labels follow the
OpenTelemetry HTTP semantic conventions: `http_request_method`, `http_route`
(absent when no route matched), and `http_response_status_code`.

- Total RPS:

```promql
sum(rate(http_server_request_duration_seconds_count{job="miconsul"}[5m]))
```

- Total RPM:

```promql
60 * sum(rate(http_server_request_duration_seconds_count{job="miconsul"}[5m]))
```

- RPM by status code:

```promql
60 * sum by (http_response_status_code) (rate(http_server_request_duration_seconds_count{job="miconsul"}[5m]))
```

- 5xx RPM:

```promql
60 * sum(rate(http_server_request_duration_seconds_count{job="miconsul", http_response_status_code=~"5.."}[5m]))
```

- Per-route RPS:

```promql
sum by (http_route, http_request_method) (rate(http_server_request_duration_seconds_count{job="miconsul"}[5m]))
```

- Per-route requests over last 5m (count/window):

```promql
sum by (http_route) (increase(http_server_request_duration_seconds_count{job="miconsul"}[5m]))
```

- Overall p95 latency:

```promql
histogram_quantile(
  0.95,
  sum by (le) (rate(http_server_request_duration_seconds_bucket{job="miconsul"}[5m]))
)
```

- Per-route p95 latency:

```promql
histogram_quantile(
  0.95,
  sum by (le, http_route) (rate(http_server_request_duration_seconds_bucket{job="miconsul"}[5m]))
)
```

## Logs Queries (Loki)

- All app logs:

```logql
{service_name="miconsul"}
```

- HTTP request events:

```logql
{service_name="miconsul"} | event=`http_request`
```

- DB query events:

```logql
{service_name="miconsul"} | scope_name=`github.com/skudra-go/ant/contrib/otel`
```

- HTTP route filter:

```logql
{service_name="miconsul"} | event=`http_request` | route=`/appointments/`
```

- DB statements over 50 ms (`duration` is in nanoseconds):

```logql
{service_name="miconsul"} | scope_name=`github.com/skudra-go/ant/contrib/otel` | duration > 50000000
```

- Failed DB statements:

```logql
{service_name="miconsul"} | scope_name=`github.com/skudra-go/ant/contrib/otel` | severity_text=`ERROR`
```

- Correlate logs by trace id:

```logql
{service_name="miconsul"} | trace_id=`<trace_id>`
```

## Traces (Tempo)

- Service traces:

```traceql
{ resource.service.name = "miconsul" }
```

Use `trace_id` from logs to jump into the trace in Grafana Explore.

## Units Reference

- `rate(counter[5m])` -> requests/second (`req/s`)
- `60 * rate(...)` -> requests/minute (`req/min`)
- `increase(counter[5m])` -> total count during the 5-minute window
- `http_server_request_duration_seconds*` -> seconds
- `1000 * ...duration_seconds...` -> milliseconds ([!NOTE] No longer needed grafana shows them correctly)
