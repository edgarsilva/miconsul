# Deployment Runbook

## Coolify Required Env Vars

Minimum runtime vars for production deploy:

- `APP_ENV=production`
- `APP_NAME`, `APP_PROTOCOL`, `APP_DOMAIN`, `APP_VERSION`, `APP_PORT`
- `COOKIE_SECRET` (must be exactly 16, 24, or 32 bytes)
- `JWT_SECRET`
- `DB_PATH`, `SESSION_DB_PATH`
- `EMAIL_SENDER`, `EMAIL_SECRET`, `EMAIL_FROM_ADDRESS`, `EMAIL_SMTP_URL`
- `GOOSE_DRIVER`, `GOOSE_DBSTRING`, `GOOSE_MIGRATION_DIR`
- `ASSETS_DIR`
- `OTEL_EXPORTER_OTLP_ENDPOINT` (startup fails without it in production)
- `OTEL_EXPORTER_OTLP_INSECURE=true` when the collector has no TLS (e.g. LGTM on Coolify); otherwise exports fail the TLS handshake

Optional database pool limits (defaults in parentheses): `DB_MAX_OPEN_CONNS` (10), `DB_MAX_IDLE_CONNS` (5), `DB_CONN_MAX_LIFETIME` (30m), `DB_CONN_MAX_IDLE_TIME` (5m).

Optional object store: `OBJECT_STORE_BACKEND` is `disk` (default, files under `ASSETS_DIR`) or `s3`. With `s3`, `S3_ENDPOINT` (host:port, no scheme), `S3_ACCESS_KEY`, `S3_SECRET_KEY` and `S3_BUCKET` are required, and startup fails naming the missing ones. `S3_USE_SSL` (false) and `S3_REGION` are optional. When the app and the object store run on the same host or network, set `S3_ENDPOINT` to the internal address (for example `rustfs:9000`) and `S3_USE_SSL=false`: a read takes about 1 ms there against about 97 ms through a public hostname behind Cloudflare, and image traffic stays off Cloudflare. Use one bucket per environment (`miconsul-prod`, `miconsul-stg`, `miconsul-dev`, `miconsul-preview`, `miconsul-local`); buckets cannot be renamed. The app creates the bucket at startup when it is missing and fails to start if the store is unreachable or refuses the credentials.

`docker compose up` also runs RustFS (`rustfs/rustfs:1.0.7`, data in the `rustfs-data` volume, S3 API on port 9000, console on 9001) and starts the app with `OBJECT_STORE_BACKEND=s3` against it. RustFS takes its root credentials from `S3_ACCESS_KEY` and `S3_SECRET_KEY` in `.env`, and the app uses the same values and `S3_BUCKET`; there are no defaults, and RustFS refuses to start without them.

The S3 credentials need list access on the bucket: without it a missing object is reported as access denied, not as not found.

The S3 contract test runs against a live service with `OBJECT_STORE_S3_TEST=1` and the `S3_*` variables set, and is skipped otherwise, CI included.

Optional runtime history for `/admin/runtime` (defaults in parentheses): `RUNTIME_SAMPLE_INTERVAL` (5s) and `RUNTIME_SAMPLE_SIZE` (720 samples, one hour at the default interval). History is kept in memory per process and resets on every deploy.

Optional one-time admin bootstrap vars:

- `ADMIN_USER`
- `ADMIN_PASSWORD`

Behavior:

- After migrations, app checks if an admin exists.
- If an admin already exists, no action is taken.
- If no admin exists and both `ADMIN_USER` + `ADMIN_PASSWORD` are set, app creates one admin user.
- If no admin exists and vars are missing, app continues without auto-creating an admin.

## Healthcheck Expectations

App health endpoints:

- `/livez` process liveness
- `/readyz` readiness (includes DB readiness)
- `/startupz` startup lifecycle (optional monitor)

Runtime image includes `curl`/`wget` for Coolify checks.

Suggested Coolify check target:

- Primary: `/readyz`
- Secondary: `/livez` for process-up validation

## Seeded vs Non-Seeded Behavior

- Seeded flow (`cmd/seed`): creates deterministic seed data including `admin@seed.local`.
- Non-seeded production flow: no seed dependency; use signup + admin bootstrap env vars if needed.

Admin access path:

- Existing admin can access admin routes directly.
- For fresh production DB without seed data, set `ADMIN_USER` + `ADMIN_PASSWORD` for first boot, then remove/rotate those vars.

## Logto Tenant Checklist (Coolify)

- Provision a Logto tenant/environment for production.
- Configure app callback/signout URLs for the production domain.
- Set runtime vars: `LOGTO_URL`, `LOGTO_APP_ID`, `LOGTO_APP_SECRET`, `LOGTO_RESOURCE`. Set all four together: with only some set, the app refuses to start. With none set, local password sign-in is used instead of Logto.
- Verify sign-in callback and API token audience after deploy.
