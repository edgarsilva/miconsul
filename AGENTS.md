# AGENTS

This file provides repo-specific guidance for coding assistants working on this project.

## Project Snapshot

- Stack: Go, Fiber v3, Ant ORM, SQLite, templ, HTMX, Tailwind/DaisyUI.
- App entrypoint: `cmd/app/main.go`.
- HTTP server and middleware: `internal/server/`.
- Routes: `internal/routes/router.go`.
- Services/handlers: `internal/services/**`.
- templ views: `internal/views/*.templ` (generated files are `*_templ.go`).
- Email templates: `internal/mailer/*.templ`.

## Principles

When two pull apart, weigh them.

**Design**
- **Experience first.** Prefer a better experience for end users, and for developers who call or maintain the code, over easier code. Ship fewer features, finished down to feedback, spacing and error states. Every control must earn its place.
- **Data first.** Design types around their main reads and writes before logic. Put intent in structures and types. DRY the structure, not every line.
- **Model the domain.** Make bad states impossible and remove branches: state machine over scattered booleans, typed model over loose parameters, map over repeated switches. Warning signs: one more `else if`, a second boolean that must match the first. Keep plain code when it is clear, local and unlikely to grow.
- **Let the compiler check it.** Give easily confused values their own types, checked once at creation. Handle every variant; an unknown one is an error. Derive types from the schema or spec that owns the shape.
- **Guard the boundaries.** Parse and validate data where it enters (requests, config, external APIs), then trust the types inside. Keep framework types at the edge and business logic in pure functions where possible.
- **Make operations idempotent.** Reach the same correct end state if run twice or after a crash at any point: compare current state with the goal, apply only the difference. Make leftovers (locks, temp files, claimed jobs, partial records) recognizable as stale. Write files to a temp path, then rename.
- **Separate before you lock.** Give concurrent writers (threads, jobs, agents) their own row, key, file or branch and merge on read. If they must share, enforce order in code (single writer, transaction, compare-and-swap), never by instruction.
- **Redesign, do not bolt on.** When a requirement does not fit, design as if it had always been there, through types, callers, tests and docs. Refactor first, change behavior second. If it outgrows the request, propose it first.
- **Explore before choosing.** For a UI interaction or architecture decision with no precedent in the codebase, compare 2-3 small prototypes side by side.

**Code**
- **[Locality of behavior](https://htmx.org/essays/locality-of-behaviour/).** A unit of code shows its behavior on its own: implementation may hide behind a good name, the call stays visible, and nothing custom enforces a rule out of sight (drivers, middleware, hidden globals). A few lines away is fine, another file is worst. Split out only what stands alone and is reused. A little visible repetition can beat a distant DRY helper.
- **Standards over custom.** Use what the language, library or spec recommends unless there is a significant reason not to.
- **Smallest change.** Use the fewest lines that solve the problem; prefer deleting to adding a layer. Make each decision in one place and pass the result.
- **Minimize reader load.** A new reader finds where a value comes from and what can change it in 30 seconds. Name values, then compose them, top to bottom. Guard clauses, no double negatives. A helper answers the one question in its name. Reuse the domain's words; name functions for what they return or do. Inline layers that only forward. Narrowest scope; return over mutate, derive over sync.
- **Values over pointers and nil.** Use plain values, and the zero value for "nothing". Use pointers only when really needed: shared or mutated state, no-copy types, large structs, library demands. Return a valid value or an error, never `nil, nil`.

**Work**
- **Subtract, then scaffold.** Remove dead code and redundant checks in the way, never security or data-loss checks, and ask before removing anything in use. Then build what later steps need (types, tests, CI), then the feature. Nothing for imagined cases.
- **Work in verifiable steps.** One change, pass its check, continue, even when a tool edits. Order commits to prove the work: failing test before fix, removal before reshape, baseline before change. Each commit is small, single-purpose and stands alone.
- **Build for the end state.** In a planned rewrite or migration, go straight to the target, without throwaway compatibility code. Say up front what may break, keep it on the branch, check what you touch, run all checks before merge.
- **Build the lever.** For non-trivial work, write the smallest script, codemod or check that does or proves it. Do one unit by hand, check the tool against it, make it safe to rerun. Commit it only if it will be reused.
- **Encode, don't write.** A rule a type, constraint, lint, test or script can enforce becomes one, proven to fail on a real violation; then delete its prose. Delete prose that restates code or a check. Keep only judgment calls, short, with an example of the mistake: task-specific ones in skills, not always-on files. Keep security and operational rules until their check passes. A repeated mistake becomes a check, never more prose. Prose that does not change results, or that justifies a workaround, goes.
- **Never block on reversible work.** Pick a sensible default, do it, show the result and why. Ask first about product direction and anything hard to undo or visible to others. Commits, pushes, PRs and merges always need the user's explicit go.
- **Guard the context window.** Read only what you need, send bulk reading to subagents, keep their summaries. Split big work into phases with few files each.

**Communication**
- **Brief.** Simplified Technical English (ASD-STE100). Checklists and fragments, not prose. Lead with what needs the reader, then result, evidence, open work and real risks. One item per question. No recaps of the process or of what the reader knows; detail on request.

**Proof**
- **Prove it.** Before saying it works, check the real thing: run the feature, read the actual value, inspect the diff. "It compiles", cached output and an agent's report are not proof. If a check fails, first make sure the check is right. Test claims about a library before relying on them.
- **Test behavior, not implementation.** Assert what callers observe: results, stored state, error types, what external services receive. Take expected values from the requirement, not the code. A test must fail when behavior breaks and pass when only internals change; fix one that does not when you touch it. Pair "never happens" with a case where it does.
- **Fix root causes.** Reproduce the bug, trace it to the first wrong decision, fix it there, and look for the same fault elsewhere. Guard only against legitimate states; other guards, retries, clamps and swallowed errors hide bugs. If it was hard to find, propose the log or metric that would have shown it.
- **Attack the premise.** When two fixes fail the same check, write down the assumption they share and test it before a third. If false, start from what the failures have in common.
- **Explain the number.** Before measuring, say which result would change the decision. Before trusting it, find its limit with a profile and rule out errors, skipped or cached work and noise. Report run count, spread and limit.

## High-Priority Rules

- Do not edit generated templ files (`*_templ.go`) by hand.
- Edit `.templ` sources, then regenerate.
- Keep Fiber APIs on v3 conventions (already migrated):
  - `fiber.Ctx` (not `*fiber.Ctx`)
  - `c.Redirect().To(...)` and `c.Redirect().Status(...).To(...)`
  - `c.Bind().Body(...)` instead of legacy body parser helpers
- Prefer `c.Context()` when passing request context to non-Fiber libraries (DB, tracing, etc.).
- In service/handler files, keep primary exported handlers/entrypoints near the top and move private helpers/utilities to the bottom.
- Avoid code fragmentation: keep module logic cohesive in `handlers.go` (transport) and `service.go` (business orchestration); split only when a concern is clearly standalone and reused.
- JSON handlers (`HandleAPI*`) live in `api_handlers.go`, next to `outputs.go`; page and fragment handlers stay in `handlers.go`.
- Request and response data (inputs and outputs):
  - Never bind requests into, or serialize responses from, `models.*` structs directly.
  - Bind request data into unexported `xxxInput` types in the service's `inputs.go`. Map them to models with methods like `toClinic(...)`, and set IDs and ownership (`ID`, `UID`, `UserID`) on the server.
  - Return JSON through unexported `xxxOutput` types in the service's `outputs.go`, built by `newXxxOutput(...)`. Use a shared model view such as `models.PublicUser` (`User.Public()`) for the fields; don't use anonymous structs as response envelopes.
  - Name inputs `<resource><Action>Input` (`clinicUpsertInput`, `appointmentCompleteInput`). Read every form value an action writes through the input, including `bookedAt` and `price`; handlers do not call `c.FormValue` for them (`c.FormValue("id")` for the resource id is fine).
  - Create: `in.toClinic(...)` returns the model, and the service inserts it.
  - Update: the service writes each column with `ant.Set`, and Ant checks each value against the model's rules. Example: `UpdateClinicByID` calls `Update(ctx, ant.Set(&c.Name, clinic.Name), ...)`. An action that writes only a few columns maps its input with `in.to<Resource><Action>Updates()` to an unexported `<resource><Action>Updates` type from `updates.go` (`appointmentCancelUpdates`) instead of the model.
  - Handlers then only orchestrate the request: bind the input, call the service, build the output.
  - One-off `fiber.Map{"error": ...}` replies are fine.
  - Tag secret model fields `json:"-" form:"-"`. Fiber's form binder ignores `json` tags.
- Keep structural refactors separate from behavior changes.
- Avoid introducing runtime `os.Getenv` reads in application/service code; route configuration access through `internal/lib/appenv` instead. If you encounter new `os.Getenv` usage outside mailer or env-loading boundaries, warn and offer to move it into `appenv.Env`.
- HTMX endpoints return only the fragment they swap, plus `CmpToastPartial` for a toast; never a full page narrowed with `hx-select`. `WithToast` only reaches full page renders.
- htmx markup and handlers (JS is required; no no-JS fallbacks):
  - Strive for hypermedia completeness: prefer anchors over buttons. Navigation, filters, timeframes and actions without form data (start/pause, remove a picture) are `<a href="<route>">` links, with htmx setting the method (`hx-get`/`hx-post`/`hx-patch`/`hx-delete`). Use a `<button>` only where an anchor can't work, like submitting a `<form>` (inside it, or linked with `form=`). Don't turn an existing link into a button without asking.
  - Put `hx-*` straight on another element only when wrapping it in a form would add needless DOM (search inputs, toggles, pickers). Never put `hx-*` on a `div`/`span` to fake a button or link.
  - Include the hypermedia attributes even though htmx makes the request: links keep their `href`; forms keep `method="POST"` and an `action` pointing at the resource the `hx-*` verb targets (`action="/clinics/<uid>"` next to `hx-patch="/clinics/<uid>"`). Don't add no-JS fallback routes (`POST /:id/patch`-style) to back them.
  - Handlers have one htmx-shaped path for every client. They return the fragment they swap, `s.HXRedirect(c, path)` to navigate after a mutation, or `RedirectWithToast`/`RedirectWithAlert` when the next page should show a message. Only `redirectWithFlash`, the auth middleware and logout check `HX-Request`.
  - URLs pushed to the address bar (`hx-push-url`, `HX-Push-Url`) are page routes, so a shared link with filters, a search or an id loads the full page.
- Request locals boundary:
  - `c.Locals(...)` writes are allowed in middleware auth/session identity binding.
  - `c.Locals(...)` reads are allowed only in `internal/views/ctx.go` and `internal/server/request.go`.
  - Everywhere else should use `s.CurrentUser(c)` and view context APIs instead of reading locals directly.
- Error handling:
  - Wrap with `fmt.Errorf("operation: %w", err)` — lowercase, no trailing punctuation, colon separator (Go `ST1005`).
  - Name the operation/action, not the function (`"enqueue reminder: %w"`, not `"EnqueueReminder -> %w"`); it survives renames and reads as a chain straight to the root cause.
  - Do not prefix wrapped/internal errors with "failed to" — it is redundant in an `error` and compounds noisily across the wrap chain.
  - Reserve natural, conversational sentences (`"could not send email, please try again"`) for user-facing messages rendered to templates/HTTP responses — not internal plumbing.
  - Sentinels: `var ErrX = errors.New("lowercase message")`; compare with `errors.Is` / `errors.As`.
  - Ant API: read and write through `s.DB.<Table>` with the shared `models.<Table>` field probes and `ant.Eq`-style conditions. Every call takes the context and returns its error; check it.
  - Single writes run without a wrapping transaction. Writes that must succeed or fail together go in an explicit `s.DB.Tx(ctx, func(tx *database.AppDB) error { ... })`.
  - Keep transactions to the fewest, fastest writes. SQLite has one writer and a transaction holds the write lock from `BEGIN` to commit, so never upload, call a third-party service or do slow work inside one; do that first (`attachProfilePic` puts the object before its transaction) and batch large writes in chunks of a few hundred rows.
  - Discard an error with `_ =` only for best-effort work whose failure must not change the outcome; otherwise return it, or log it and tell the user.

## templ Guidance Source

- For templ syntax/rules, use: `docs/ai/templ_llms_compact.md`.
- Only load that document when the task touches templ/view/email templates.
- `internal/views` and `internal/mailer` are presentation only. They render the values they are given and never query the database or call services. The service loads and preloads, then passes the finished models in.
- If task is not templ-related, skip it to keep context focused.

## Ant Guidance Source

- For a signature, use `go doc`: `go doc github.com/skudra-go/ant.Query.When`.
- For how a feature works, use the local docs in `~/.config/agents/docs/ant/`, or `https://skudra.net/<page>.md` when they are missing. Grep `llms.txt` for the page, then print only that page:
  `awk -v p="/queries/joins" '/^Source: /{on=($2 ~ p"$")} on' ~/.config/agents/docs/ant/llms-full.txt`
- Read the page before writing a new kind of Ant query or saying Ant can't do something. Never read `llms-full.txt` whole (144,000 tokens).
- The local docs match Ant v0.8.0. When `go.mod` moves to another version, download `https://skudra.net/llms.txt` and `https://skudra.net/llms-full.txt` again.

## templ Naming

One rule: namespace + what + kind. The namespace is the domain, singular and named like its `services/<pkg>`, whenever there is one; `Cmp` only for truly generic components. Spell words out (allowed: `Btn`, `Li`, `Nav`, `Img`, `Oob`, and other daisyUI/Tailwind/htmx vocabulary), and drop words the kind or types already imply.

| What | Rule | Examples |
|---|---|---|
| Page | Domain + action + `Page`; `Form` for the one page that serves both new and edit | `AppointmentIndexPage`, `AppointmentStartPage`, `ClinicFormPage`, `AuthLoginPage` |
| Layout | Domain + `Layout`; generic ones are just what + `Layout` | `AuthLayout`, `RootLayout`, `DefaultLayout`, `BackBtnLayout` |
| Part (rendered inside a page or by a handler) | Domain + what (+ kind: `List`, `Li`, `Form`, `Btn`, `Section`…); no `Partial`/`Frg` suffix. A response that swaps several targets is named for what it shows, and its doc comment lists every target | `AppointmentList`, `AppointmentLi`, `AppointmentClinicPicker`, `AppointmentSessionToggle`, `DashboardFeed` |
| Generic component | `Cmp` + what + kind | `CmpBackBtn`, `CmpStatusBadge`, `CmpEmailInput`, `CmpToastRegion`, `CmpLargeAvatar` |
| Icon | `Cmp` + name + `Icon` | `CmpCalendarIcon` |
| Piece made for one owner | unexported, owner + what | `navbarThemeBtn`, `navbarSearch`, `patientCountryOption` |
| Helper | next to its component, owner + what | `pickerIsSelected`, `toastLevelClass`, `feedEventTitle` |
| Email (mailer) | Domain + what + `Email` | `AppointmentBookedEmail`, `AuthPasswordResetEmail` |

`Partial` stays only where the component renders an htmx `<hx-partial>` element (`CmpToastPartial`).

Routes and handlers split by action (`GET /clinics/new` → `HandleNewPage`, `GET /clinics/:id` → `HandleEditPage`); both render the resource's Form page, and its section decides which state to show, since it re-renders itself after an htmx save. No `"new"` id sentinel.

Handler names don't repeat their package's name (`clinic.HandleCreate`, not `HandleClinicsCreate`); keep words that name another actor or resource (`HandlePatientConfirm`, `HandleAdminUpdateUser`). `Page` marks a GET that returns a full page; fragments, files, redirects and JSON don't take it.

## Service Method Naming

Name data-access methods `<Verb><Model>[By<Field>]`, verb first. Exported or unexported by use. The verbs are `Take`, `Find`, `Create`, `Update`, `Delete`, `Count` and `Exists`, each mapped to one Ant call.

- `Take` (`First`): one row, `ant.ErrNotFound` if none, singular model (`TakeClinicByUIDAndUserID`, `TakeAppointmentByToken`, `takeUserByEmail`). `By<Field>` lists every filter field, owner included (`TakeAppointmentByUIDAndUserID` for the owner-scoped lookup, `takeAppointmentByUID` for the jobs path). A `...OrZero` suffix returns the zero model instead of the error (`takePatientOrZero`, `takeClinicOrZero`).
- `Find` (`All`): many rows, plural model (`FindPatientsBySearchTerm`, `FindRecentClinicsByUserID`, `FindAppointmentsBy` for a filter struct); ids only when that is all it returns (`findClinicIDsBySearchTerm`).
- `Create` (`Insert`): one new row (`CreateAppointment`, `createUser`).
- `Update` (`Update`): writes columns of the rows a condition matches; `By<Field>` names the condition, and an aspect goes before it when the method writes only those columns (`UpdateAppointmentByID`, `UpdateAppointmentSessionByID`, `UpdateUserThemeByID`).
- `Delete` (`Delete`, soft for models with `ant.DeletedAt`): `DeleteAppointmentByID`.
- `Count` and `Exists`: `countUsers`, `exists<Model>By<Field>` (`existsClinicByUIDAndUserID`).
- A domain action that is not plain CRUD keeps its domain verb (`ConfirmAppointment`, `clearUserConfirmToken`).
- No `With` suffix. No resource-first prefix (`userFetch`); the model name follows the verb.
- Normalizers are `normalize<Model>` (`normalizeClinic`).
- Ant query scopes (functions of an `ant.Query`) are value-receiver methods on the model, in the model's file, named for the condition they add (`Appointment.BookedIn(timeframe)`, `Appointment.WithStatus(statuses...)`). They ignore their receiver and call them on the probe already at hand (`a.BookedIn(timeframe)`).
- Model query methods that change the result type, such as a join, take the query as their first argument and return the new one (`Patient.SearchByTerm(query, term)`). Build the query in its own variable first, then pass it: `query := s.DB.Patients.Where(...).Limit(50)`, `p.SearchByTerm(query, term).All(ctx)`.
- Object store calls (`objstore.Store`) use the S3 verbs `Put`, `Get` and `Delete`, and so do the helpers that make them (`PutProfilePic`, `deleteReplacedPic`). Never `Save`, `Open`, `Remove` or `Fetch` for them. HTTP response helpers keep Fiber's verbs (`SendObject`).

## Data Rules

- Association ids (`user_id`, `clinic_id`, `patient_id`, `owner_id`) are `NOT NULL` with no default, so the database rejects a missing one. Other columns are `NOT NULL DEFAULT ''`/`0`.
- Model columns are plain values, never pointers; a `Required` rule rejects an association id of zero.
- A to-one Ant relation is a pointer (`Patient *Patient`). `Appointment.AfterInclude` fills relations that are missing on every appointment a query returns, so views and mailers read the relations of a saved appointment without nil checks. An appointment that is not saved has the relations you set, or none.
- A deleted patient or clinic keeps its row. Load the ones a record already refers to with deleted rows included (`Appointment.WithPatientAndClinic`, `takePatientOrZero`), and show them with `PatientName` and `ClinicName`, which mark them. Only a new choice, such as a picker search or a different clinic on an appointment, is limited to rows that are not deleted.
- Create a record with its relations set to the loaded rows (`toAppointment(user, clinic, patient, token)`) and call `Insert`: Ant links a parent that already has its key and does not write it again. A blank relation on a value you insert is refused by the rules of its model.
- Rules of one field go in the model's `Configure` with `b.Validate` (`Patient`, `Clinic`, `Appointment`); a rule that spans fields goes in its `Validate` method (`User`). `BeforeInsert` fills a blank `UID`. Ant runs the rules first, so a rule on `UID` would reject a blank one.
- Write with plain calls (`Insert`, `Update`, `Delete`), not `ant.Session`. `Insert` runs rules and hooks. `Where(...).Update(...)` and `InsertMany` run the rules of the fields they write; set the `UID` yourself for `InsertMany`. `Update` has no entity, so a model's `Validate` method does not run: `User` keeps its profile rules in `ValidateForm` and calls it before the update.
- Limits that a rule and a form share are constants in `internal/models/base.go` (`models.NameMaxLen`); templates read them.
- Show a failed rule with `models.ValidationMessage(err)` in the toast and `SetFieldErrors(err)` on the fields of the form.

## Code Rules

- No comments. Allowed: doc comments in the language's standard format (GoDoc) and tool directives (`//go:generate`, `//lint:ignore <check> <reason>`). Doc comments state what the code does, never why it was written or how it got its form. A comment that explains a workaround means the fix is wrong: fix the cause or propose the correct fix.
- Name files with underscores, not hyphens, unless a tool requires the name.
- Domain features (`internal/services/<pkg>`, except `auth`: clinic, patient, appointment, dashboard) are self-contained: they do not import other features' code, not even types. Platform code may be shared: `internal/server`, auth and session, `internal/mailer`, `internal/views`, `internal/lib/*`, `internal/models`, DB and clients, `internal/lib/appenv`. This is a guideline: use judgment at the border.

## Verification

- Before merge, put verification evidence in the PR: browser check, runtime check, test output, screenshot or video. Match it to the change.
- Keep a feature map in `docs/features.md`, from the user's view: feature -> how the user reaches it -> what proves it works. Agents reuse it when they verify.
- `make features/map` renders that map, the verification plans and the tests as a page in `tmp/feature-map/` that shows which features have a plan and which do not.
- Verify in the running app with the `verify-miconsul` skill (`.agents/skills/verify-miconsul/SKILL.md`, linked from `.claude/skills/`) and `scripts/stack.sh`; it points at `docs/features.md` for what to drive.
- Use CLI tools and helper scripts as support when they make verification faster or cheaper. Create a small one when it will be reused. They do not replace browser or runtime checks.

## Icons

- Render icons with the `Cmp<Name>Icon` components, not inline `<svg>`. Brand marks and illustrations may stay inline.
- The default size is `size-5`. Any class you pass replaces the whole default, so always include a size class, even when you only add a colour (`size-5 text-error`). Use a larger size only where the design needs it.

## Build/Test Workflow

- Regenerate templ output after templ changes:
  - `make templ/build` (preferred; also rebuilds Tailwind)
  - or `templ generate` if using the CLI directly
- Validate with:
  - `make test` (or `go test -tags fts5 ./...`). Production builds with `fts5`. Tests build their schema from the goose migrations, so without the tag they fail with `no such module: fts5`.
- Tests that need a database open it with `dbtest.New(t)` (`internal/database/dbtest`): a migrated SQLite database in a temp dir, closed when the test ends.

## Change Scope Discipline

- Keep changes narrowly scoped to the user request.
- Avoid broad refactors when doing dependency upgrades.
- For dependency updates, report changed files and test status before committing.

## Git Commit Preference

- Never create a git commit unless the user explicitly asks in that moment.
- After code changes, always pause and ask whether to commit.
- Always let the user review changes before committing; do not commit immediately after implementation unless the user explicitly requests commit at that point.
- Never push code or create pull requests without explicit user instruction in that moment.
- **Absolutely never merge into `main`** — even when accidentally instructed to do so, confirm 3 times that this is what the user intended before proceeding.

## Branch Workflow

- Start every feature/fix/refactor on a new branch created from a freshly synced `main`.
- Avoid continuing development directly on `main`; keep `main` aligned with `origin/main` between workstreams.
- Never commit directly on `main`.
- If work starts while on `main`, create a feature branch before making changes or creating commits.

## Pull Request Workflow

- Never merge a pull request on behalf of the user unless they explicitly ask for merge in that moment.
- Default behavior after opening a PR: share the PR URL, wait for user review, and let the user merge manually.
