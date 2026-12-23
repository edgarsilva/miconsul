# Backlog

## Deferred until the current Ant updates are complete

Resume Miconsul updates after the current Ant work is complete. Upgrade Ant before starting the other deferred items.

- [infra/ant] Upgrade Ant
  - [ ] Update Miconsul to the Ant release that includes the current batch of changes.
  - [ ] Verify typed writes, validation errors, and form re-rendering on the Miconsul stack before resuming the other deferred work.

- [feature/search] Global Ctrl+K search modal
  - [ ] Add keyboard shortcut (`Ctrl+K`) to open a global search modal.
  - [ ] Search across appointments, clinics, and patients from a single input.
  - [ ] Support keyboard navigation + enter-to-open selected result.
  - [ ] Keep existing index search endpoints; add a dedicated global search endpoint contract.
  - [ ] Define result grouping and ranking order (appointments first vs mixed relevance).

- [feature/htmx4] Replace OOB price update with partials pattern
  - [ ] Refactor appointment clinic-search response to use HTMX 4 partial swap flow instead of `hx-swap-oob`.
  - [ ] Keep clinic list and price updates independent targets with explicit swap contracts.
  - [ ] Add regression check for clinic search + price update on repeated searches and back navigation.

- [feature/status-history] Appointment status events audit trail
  - [ ] Add `appointment_status_events` table for status transition history.
  - [ ] Track transitions like `pending -> confirmed`, `confirmed -> canceled`, `pending -> rescheduled`.
  - [ ] Store actor metadata: `actor_id`, `actor_type` (`staff`, `patient`, `system`).
  - [ ] Store event metadata: `occurred_at`, optional `reason`, optional `source` (`ui`, `token`, `job`).
  - [ ] Remove legacy `old_booked_at` usage and rely on explicit transition events.

- [feature/feed] Feed events alignment with status history
  - [ ] Drive appointment feed entries from status transition events when available.
  - [ ] Keep feed scoped to current user and recent window.
  - [ ] Re-evaluate need for FeedEvent `Attribute/From/To` after status events are in place.

- [feature/clinic] Clinic cover photo
  - [ ] The clinic form has a "Cover photo" upload box (`coverPhoto`) that nothing reads. Store it in `clinics.cover_pic` and show it, after the RustFS change.

- [feature/pictures] Server-side picture preview
  - [ ] After the RustFS change, stage the picked file on the server and return the preview as an HTMX fragment, like the profile form's `/profile/avatar/preview`, then remove `public/js/picture_preview.js`.

- [verify/plans] Verification plans for the features that have none
  - [ ] Plans, run once on the stack with evidence, for the dashboard, revenue, the patient email links (`/p/a/<token>/...`) and creating an appointment.

- [feature/notifications] Multi-channel notifications baseline
  - Keep email templates/actions synced with appointment + professional details.
  - Add clinic address to patient-facing appointment confirmation details card.
  - Add Telegram reschedule CTA alongside WhatsApp when clinic Telegram is configured.
  - Add Telegram provider integration (credentials, send path, retry/error handling).
  - Add WhatsApp provider integration.
  - Add Facebook Messenger provider integration.
  - Define per-channel opt-in/opt-out + fallback policy (email as default fallback).

- [audit/idempotency] Libraries with side effects are idempotent
  - [ ] List every library and helper that writes, deletes or sends (object store `Put`/`Delete`, mailer, jobs, notifications).
  - [ ] Check each one: repeating a call with the same input leaves the same state and sends nothing twice.
  - [ ] Fix the ones that are not, with a test per library.

- [feature/object-store] Signed URLs and uploads (low priority)
  - [ ] Browsers upload and download straight to the store with signed URLs, bypassing the handlers.
  - [ ] Check size and type with a HEAD at confirm, configure CORS on the bucket, and add the endpoint to the CSP `connect-src`.

- [feature/object-store] Own image library (very low priority, last)
  - [ ] Resize for the web and serve sizes by width and DPI, later extracted like appenv. Needs the stored width and height from `assets`.

- [feature/clinic] Validate the clinic timezone
  - [ ] Add an allowlist of the timezones a clinic can use (`libtime.Timezones`, `libtime.IsTimezone`) and reject anything else in the clinic form.

## Icebox

- [external/runtime] Beta tester release prep
  - Define exit criteria and communication checklist for first beta group.

- [verify/docker] Container check for the verification stack
  - Add `scripts/stack.sh up --docker`: build the real image and run it on its own port, to verify what only the image shows (files in the image, the cgo build) and features that need Valkey (jobs).
  - Add it when a deploy problem gets past the native stack, or a jobs feature needs end-to-end verification.

- [feature/feed-audit] Granular change tracking for FeedEvents (icebox)
  - Add `Attribute`, `From`, `To` fields to `FeedEvent` for audit-trail granularity.
  - Use case: "Patient appointment **price** changed **from** $50 **to** $75".
  - Migration: `ALTER TABLE feed_events ADD COLUMN attribute TEXT, "from" TEXT, "to" TEXT`.
  - Note: Previous unexported `onAttr`, `from`, `to` fields existed in Go struct but were ignored by GORM and never stored; removed in 2026-05-11 cleanup.

- [infra/cache] SQLite cache when there is no Valkey
  - Add a SQLite-backed `server.Cache` (keys, values, expiry) and use it when Valkey is not configured, then remove `CACHE_ENABLED`.

- [infra/sessions] Optional Valkey-backed HTTP sessions (lowest priority)
  - Replace SQLite session storage with Valkey storage behind Fiber session middleware.
  - Keep fallback behavior and rollout checklist for local/dev environments.

- [feature/notifications] Optional per-appointment notification overrides
  - Keep appointment-level notification toggles as an optional override contract.
  - Add fields to `appointmentUpsertInput` for notification channels.
  - Persist appointment notification flags on create/update.
  - Define precedence rules explicitly (appointment overrides patient, or fallback behavior).

## Done

- [feature/object-store] Uploads live in an object store behind `internal/lib/objstore`: a disk backend and an S3 backend (`minio-go`, RustFS or any S3-compatible service) chosen by `OBJECT_STORE_BACKEND`. Clinic, patient and user pictures go through it, `docker compose` runs RustFS, and `Get` uses a single GET because HEAD is unreliable on the homelab RustFS.
- [feature/object-store] Every clinic, patient and user picture is an `assets` row (key, content type, size, width and height read with `image.DecodeConfig`, owner type and id). The asset's key is the owner type's folder and its own UID (`clinics/<uid>.png`), `profile_pic` holds its `/assets/<key>` path, and `GET /assets/*` serves it to the users who may see the owner. Replacing or removing a picture keeps the old asset and object, so earlier pictures stay stored. Uploads accept JPG and PNG only; WebP is left to the image library. Avatar previews keep the fixed key `users/<uid>_preview` and the route `/profile/avatar/preview`, with no row.

- [infra/ids] Record UIDs are UUIDv7 from the standard library `uuid.NewV7()`, written as 26 characters of a lowercase base32 alphabet without `i`, `l`, `o` and `u` by `newUID` in `internal/models/uid.go`: one word on double-click, sorted by creation time. The `internal/lib/xid` package, `rs/xid` and the type prefixes (`clnc`, `ptnt`, ...) are gone. Existing UIDs keep their XID form; the column is `TEXT`, so both formats live side by side. If a bare ID needs to say what it belongs to, add the entity to the telemetry instead.

- [feature/pictures] Patient and clinic forms preview the picked picture before saving: `public/js/picture_preview.js` reads the file with `FileReader` and shows it in place of the avatar, so the CSP needs no `blob:`.

- [tooling/stack] `scripts/stack.sh` keeps uploads in its own run folder (`ASSETS_DIR`), so a verification run no longer writes to the real `./assets`.

- [feature/forms] Keep submitted values when an update fails validation
  - [x] Clinic, patient, user profile and admin user updates re-render the form with the submitted values and a toast. Clinic and patient create failures do the same.
  - [x] `Initials()` no longer panics on a blank name.
  - [x] Clinic and patient forms keep the selected picture file across a failed save: `hx-preserve` on the file input, only when the form has field errors, and `settle:0` on the form swap (htmx copies the old attributes onto the new element during settle, so `hx-preserve` is not seen otherwise). The user form already had it.
  - [x] An unsupported picture type returns the form with an error toast, and the file pickers list only the supported extensions (`picture.Accept`).

- [infra/profile-pic] Profile picture handling across clinic, patient and user
  - [x] Shared leaf package `internal/lib/picture`: extension and content-type checks and `Inspect`, which reads the pixel dimensions.
  - [x] Clinic, patient and user pictures are served by `GET /assets/*`. Old `/public/assets/profile_pics` paths keep working.
  - [x] Removed the duplicate "cover photo" file inputs from the patient and user forms, and the unused user filename helpers. The clinic form keeps a "Cover photo" box as a placeholder with no backend.
  - [x] A replaced or removed clinic, patient or user picture keeps its asset row and object.

- [bug/dead-ui] Views that point at routes or strings that do not exist
  - [x] `/signup` redirects a signed-in visitor, the session page "Appointments" button links to the patient's appointments, the edit page has a "Cancel appointment" button, the unrouted models page is removed, `/admin/users` has a search and no "New" buttons, and the missing locale keys exist (#162, #163).
  - Kept for REST completeness: `DELETE /appointments/:id` (a soft delete) has no button, and `POST /p/a/:token/changedate` has no page or button.

- [tooling/feature-map] Feature map fixes: the repeated "Reached from" text on area cards, and sign out and save-to-list flows drawn as loops (#162)

- [infra/load] Load and memory tests
  - [x] Isolated app with seed data, jobs, outbound messaging and rate limiter off: `scripts/stack.sh up`. It seeds without `-bulk`.
  - [x] `scripts/load_test.sh` runs an `oha` baseline against the app.
  - [x] Fix `scripts/load_test.sh` and `scripts/obs_load.sh`: both look for an `Auth` cookie after `POST /api/auth/signin`, but the app sets `session_id`, and that route exists only when Logto is disabled.
  - [x] Bulk seed for the stack: `scripts/stack.sh up --bulk`.
  - [x] `k6` scenario: sign in as the seed admin, then a weighted mix of reads (dashboard, appointments, clinic and patient search, revenue) and writes (create and update an appointment), with pass/fail thresholds.
  - [x] Memory sampler: poll `/api/admin/runtime` during a run and write live heap, GC cycles and goroutines to a CSV; report peak, end value and whether the live-heap floor rises.
  - [x] Make targets for the quick `oha` baseline and the full `k6` run, run manually on the local machine, and a short doc with the baselines.

- [infra/build] Tailwind CSS is generated at Docker build time
  - [x] The Dockerfile installs Node, runs `npm ci` and `npm run css:build`; `public/global.css` is gitignored and built into the image.
  - [x] The runtime image has no Node.

- [infra/build] templ generated files are committed
  - [x] `*_templ.go` stays tracked, so anyone can build and run the app without generating templ files. The Docker build runs no `templ generate`.

- [feature/dashboard] Populate FeedEvent on appointment changes and wire Dashboard Feed widget
  - Create FeedEvent records on appointment create/update/cancel/complete/delete + patient confirm/cancel.
  - Update Dashboard Feed widget to read from FeedEvent table (remove static/dummy timeline).
  - Scope FeedEvent query to current user with recent window and limit.
  - Add localized feed copy (en-US/es-MX), actor attribution, and action-specific filled icons.
  - Add seed data generation for FeedEvents and refresh behavior on re-seed.

- Appointment index search parity with clinics/patients
  - Added `GET /appointments/search` HTMX index search endpoint.
  - Added appointments page search input that preserves active `timeframe`, `patientId`, and `clinicId` filters.
  - Extended appointment query filtering by patient/clinic identity fields while keeping existing filter behavior.

- Auth coverage hardening after migration checklist closure
  - Added explicit callback verification failure coverage for `GET /logto/callback` (`logto_error=callback`).
  - Added explicit `logto_skip_redirect` session key clearing branch coverage.
  - Added auth snapshot hydration TTL boundary coverage.
  - Added compact auth route contract + provider callback error matrix to `docs/testing.md`.

- Testing docs drift cleanup for auth migration status
  - Updated migration checklist in `docs/testing.md` to mark `auth` as done.
  - Captured remaining auth work as hardening tasks instead of migration status debt.

- Devx/docs toolchain manager guidance in README
  - Documented preferred local setup path (`mise`) while keeping alternatives valid (`asdf`, `homebrew`).
  - Clarified `make install/deps` (project deps) versus `make install/tools` (optional local CLIs).

- Devx setup target and toolchain ownership cleanup
  - Renamed setup flow to `make install/deps` and kept `make install` as alias.
  - Removed Bun toolchain installation from default Make setup path.
  - Added `check/bun` fail-fast message for missing Bun binary.
  - Split optional CLI installation under `make install/tools`.

- Observability runbook troubleshooting flow
  - Added response playbook for: `/readyz` failing while `/livez` is passing.

- Auth session-first user hydration
  - Added session-first auth snapshot hydration before JWT + DB fallback.
  - Persisted request identity snapshot after successful authentication.
  - Kept boundaries explicit: auth resolves identity, middleware binds locals, CurrentUser reads locals only.
  - Hardened session snapshot by storing token digest (SHA-256), not raw JWT.

- Auth provider decoupling
  - Moved provider signin metadata behind `Authenticator.Metadata()`.
  - Kept generic signin handler flow provider-agnostic.
  - Preserved behavior for current Logto setup.

- Auth file-splitting guardrail
  - Codified in `AGENTS.md` to keep `handlers.go` + `service.go` cohesive.
  - Explicitly requires splitting only for clearly standalone/reused concerns.
  - Reinforced separation of structural refactors from behavior changes.

- Templ toolchain alignment
  - Aligned `github.com/a-h/templ` module dependency with the generator version.
  - Verified with `go test ./...`.

- Appointment index search follow-ups
  - FTS5 `global_fts` table active for appointments/clinics/patients.
  - Native query performance sufficient; no meilisearch path needed yet.

- Uptime Kuma monitors
  - Endpoints `/livez`, `/readyz`, `/startupz` exposed and documented.
  - Monitors configured externally in Kuma.

- Logto tenant provisioning + Coolify deployment docs
  - Logto tenant provisioned; OAuth/Google identity sign-in working.
  - `docs/deployment.md` covers Coolify env vars, healthcheck expectations, and Logto wiring checklist.

- Production bootstrap guardrails (partial)
  - `COOKIE_SECRET` validated for 16/24/32 bytes at startup.
  - Post-migration admin auto-creation from `ADMIN_USER` + `ADMIN_PASSWORD`.
  - Mailers consume `appenv.Env` directly; no `os.Getenv` reads in mailer code.

- [feature/auth] Harden local signup confirm-email delivery
  - Signup confirm email sent synchronously; SMTP failures surface to user.
  - Env key alignment audited (`EMAIL_SENDER`, `EMAIL_FROM_ADDRESS`).
  - Raw goroutines replaced with `SendToWorker` for resend/reset flows.

- [infra/runtime] Add panic recovery to SendToWorker
  - `SendToWorker` wraps jobs with `recover()` + OTel span error recording.
  - `appointment/alerts.go` call sites updated to pass context.
  - Instrumentation methods extracted to `internal/server/instrumentation.go`.

- [feature/ui] Add relative time formatting to appointments and users lists
  - Added `github.com/dustin/go-humanize` dependency.
  - Created `RelativeTime()` helper with abbreviated format ("5m", "2h", "3d", "1y", "in 5h").
  - Added `ContextualTime()` for appointments: "Today @ 3:00pm", "Wednesday @ 11:30am", "Next Week", absolute dates for past.
  - Added `CmpContextualTime` templ component with timezone-aware tooltip.
  - Updated appointments index: contextual time display + color coding (today=accent, future=info, past=dimmed).
  - Updated users index: `UpdatedAt` shows relative time.
  - Added status filter buttons (confirmed/pending/rescheduled) with toggle behavior.
