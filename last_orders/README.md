# Last Orders Backend

Last Orders is a Firebase-backed application which responds to changes and external
events by producing Truths and executing durable work through
[Cellar](../cellar). See [docs/adr/0008-app-structure.md](docs/adr/0008-app-structure.md)
for the architecture this codebase follows.

## Module and references

- Module: `last_orders`
- Uses the local Cellar module via `replace cellar => ../cellar`

## Structure

- `cmd/last-orders/main.go`: process entry point.
- `internal/lastorders/app`: application composition root.
- `internal/lastorders/components`: reusable infrastructure
  (`firebaseidempotency`, `idempotency`, `recurrence`).
- `internal/lastorders/truths`: the catalogue of Truths (typed observations),
  their dispatch registries, and the durable envelope idempotency uses to
  carry a Truth to its Fanout. See [docs/adr/0009-truths.md](docs/adr/0009-truths.md)
  and [docs/adr/0010-truth-terminology.md](docs/adr/0010-truth-terminology.md).
- `internal/lastorders/database/listeners`: Firebase-specific listeners which
  convert database changes into Truths.
- `internal/lastorders/plugins`: connectivity between Truths and units of work.
- `internal/lastorders/basestore`: shared SQLite base store.

Event Venue recurrence creates Meets through `CreateMeetForEventOccurrence`.
Its durable fanout and handler retain the historical `truths.create_event_poll`
and `recurrence.create_event_poll` names, and their payload fields remain unchanged.
Recurrence resolves exactly one public `ampubnight` Group from the existing
Group projection and writes its opaque ID as Firestore `groupId` in the same
transaction as the Meet and its initial vote and attendance documents. If the
exact default Group is unavailable, recurrence fails without creating a Meet.
Ticket 05 explicitly brings these Meet-writer changes into scope after the
original Group API specification deferred them. In the Meet completion feature,
ticket 01 derives completion from the selected Venue while preserving temporary
dual-writes for older clients. The final ticket removes the stored completion
write after the maintainer's compatibility window.

See `docs/adr/` for architecture decisions and `docs/cdd/` for component design
documents. See [docs/meet-completion-model.md](docs/meet-completion-model.md)
for the Meet completion invariant and rollout requirements.

The accepted [multiplexed live-subscription design](docs/cdd/0026-multiplexed-live-subscriptions.md)
and [transport decision](docs/adr/0016-multiplexed-live-subscriptions.md) specify
the planned replacement of independent browser SSE connections. Implementation
is pending; these documents do not change the current runtime or setup commands.

## Group Membership Requests

`PUT /api/groups/{group_id}/members/{user_id}` requests membership of an
existing Group. The backend authenticates the caller and authorises the
request before idempotently ensuring the target user's membership. Joining
does not itself grant any additional permissions.

Permission to join is not inherently restricted to public Groups. Public
visibility permits authenticated users to join, while site-administrator
authority also permits joining a private Group. A site-administrator grant
requires the caller's entry in `roles/admin` to be the boolean value `true`;
the backend reads this authority within the membership transaction.
Future Group-access grants may provide additional ways to authorise joining.
Site and Group administrators should also be able to add other users through
this endpoint in the future.

The current implementation supports callers joining as themselves only.
Administrator-managed additions and other Group-access grants are not yet
implemented.

The membership transaction preserves other members and Group fields, performs
no write for an existing true membership, and invalidates the serving instance's
Group-authorisation cache before returning `204`. Other instances continue to
use the listener invalidation and TTL policy in ADR-0014.

Deploy this endpoint before the frontend's automatic default-Group enrolment.
The frontend joins only the discovered public `ampubnight` Group after sign-in,
including restored sessions, before rendering authenticated routes.

## Application time

`app.Config.Clock` optionally supplies the current application instant. The app
shares it with Cellar scheduling, recurrence, London daily token limits, and
durable email and notification retry deadlines. When omitted, the app uses
system time. After advancing an injected clock, call `App.NotifyScheduling()`
to wake Cellar to recheck due work. Network and authentication timeouts, SSE
heartbeats, process supervision, and shutdown allowances remain on real time.

### E2E clock control

The mutable clock and its control server are compiled only into a binary built
with `-tags=e2e`. Such a binary requires `LAST_ORDERS_E2E_INITIAL_TIME` as an
RFC3339 instant with an explicit offset, plus
`LAST_ORDERS_E2E_CLOCK_ADDR` set to an explicit loopback IP and port. Startup
fails before database reset or app initialisation unless Firestore and Auth use
loopback emulators in the same `demo-` project, credentials are absent, Auth
emulator tokens are explicitly allowed, and email, push, and Auth deletion
remain non-live. The clock is frozen at the supplied instant until advanced.

The harness control server is separate from the application API and binds only
to the configured loopback address. `GET /clock` returns the current instant.
`POST /clock` accepts `{"instant":"2026-07-04T16:00:00+01:00"}`. Invalid
instants return 400, backwards advances return 409, and an equal instant is an
acknowledged no-op. A successful response includes the accepted `instant` and
`scheduling_notified`; notification means Cellar was asked to recheck deadlines,
not that business work completed. Harnesses must await their own observable
outcomes. Each backend process owns its clock; cross-process atomic advances and
clock resets within a scenario are unsupported.

Ordinary binaries omit the mutable clock and control server and reject the E2E
clock environment settings. The release image build disables Go environment
configuration and checks that tagged source files are absent.

## System model

The public API and background processing have separate runtime roles. In the
current Docker deployment, `last-orders` runs both roles in one process. The
component subcommands run either role on its own. A split Scaleway deployment
uses the same image for two containers:

```mermaid
flowchart LR
    Browser[Frontend / browser] -->|public HTTPS| Public[Scaleway public endpoint]
    Browser -. DNS lookup .-> CF[Cloudflare DNS]
    CF -. resolves hostname to endpoint .-> Browser

    subgraph VPC[Scaleway VPC]
      subgraph PN[Private Network]
        HP[HandPump container<br/>public API + read projections]
        LH[Landlord container<br/>notifications + housekeeping + email]
        HPDB[(HandPump local projection cache)]
        LHDB[(Landlord /data SQLite<br/>durable work + email status)]
        HP --> HPDB
        LH --> LHDB
        HP -->|email history HTTP call + bearer token| LH
      end
      DNS[Scaleway private DNS<br/>*.internal]
      HP -. resolves LANDLORD_INTERNAL_URL .-> DNS
      FS[(Firestore)]
      HP <--> FS
      LH <--> FS
    end

    Public --> HP
```

In the split deployment, only HandPump has the public endpoint and custom
domain. Landlord's `private_endpoint` is reachable from the VPC and is the value
used for `LANDLORD_INTERNAL_URL`; Landlord's public endpoint should be disabled.
HandPump forwards email-history requests to Landlord, which queries its own
SQLite state. HandPump and Landlord use separate database paths and volumes.

In combined mode, the public endpoint still serves HandPump routes, while the
internal email-history call goes to a loopback-only Landlord listener in the
same process. The Docker image's default command selects this combined mode.

See Scaleway's [Serverless Containers Private Networks guide](https://www.scaleway.com/en/docs/serverless-containers/how-to/use-private-networks/)
for enabling and retrieving the private endpoint, and its [private DNS guide](https://www.scaleway.com/en/docs/vpc/reference-content/dns/)
for the `.internal` hostname format.

## Run

Install dependencies and run tests:

Go 1.27.4 or newer is required, including standard-library security fixes.
With `GOTOOLCHAIN=auto`, Go selects the required version from `go.mod`.

```powershell
go mod tidy
go test ./...
```

Install Staticcheck from a temporary module (the same versions are used in CI).
Run this in a separate PowerShell session:

```powershell
$toolDir = Join-Path ([System.IO.Path]::GetTempPath()) ("staticcheck-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $toolDir | Out-Null
try {
    $env:GOTOOLCHAIN = "go1.27.4"
    $env:GOWORK = "off"
    go -C $toolDir mod init staticcheck-build
    if ($LASTEXITCODE -ne 0) { throw "Failed to initialize Staticcheck build module" }
    go -C $toolDir get honnef.co/go/tools/cmd/staticcheck@v0.8.1 golang.org/x/tools@v0.51.0
    if ($LASTEXITCODE -ne 0) { throw "Failed to resolve Staticcheck dependencies" }
    go -C $toolDir install honnef.co/go/tools/cmd/staticcheck
    if ($LASTEXITCODE -ne 0) { throw "Failed to install Staticcheck" }
} finally {
    Remove-Item -LiteralPath $toolDir -Recurse -Force
}
staticcheck ./...
```

The temporary build pins Staticcheck v0.8.1 with x/tools v0.51.0 to support the
Go 1.27 export format; installing Staticcheck v0.8.1 directly with `@v0.8.1`
uses an older, incompatible x/tools version. The executable is installed into
`GOBIN` (or `GOPATH\bin` by default); no tooling module remains in the repository.
From the repository root, run `./run-tests.ps1 -Staticcheck` to execute it.

Run the application:

```powershell
go run ./cmd/last-orders -db-path=./last-orders.db
```

The default command runs the combined production composition. For component
debugging, the same binary supports `landlord` and `handpump` subcommands:

```powershell
$env:LANDLORD_INTERNAL_TOKEN = [guid]::NewGuid().ToString("N")
go run ./cmd/last-orders landlord -db-path=./landlord.db
go run ./cmd/last-orders handpump -db-path=./handpump.db -landlord-url=$env:LANDLORD_INTERNAL_URL
```

Landlord shutdown draining is opt-in with `-shutdown-drain-timeout`. Zero keeps
the existing immediate-stop behaviour; a positive duration bounds the whole
graceful shutdown, including stopping listeners and endpoints. Negative values
are rejected. The option applies to Landlord and the default combined mode; it
does not change HandPump lifecycle behaviour. Choose a value below the hosting
platform's termination allowance.

Draining closes periodic timer production at its source and stops new Firestore
claim attempts, then allows runnable work for confirmed claims to finish until
quiescence or the deadline. Queued timer occurrences cannot start scans, and
in-flight callbacks cannot reschedule after closure. Future retries and rate limits
are not bypassed. A deadline, execution failure, abrupt termination, or disappearing ephemeral SQLite database can still
lose unfinished work; draining is best-effort, not a delivery guarantee. Retained
SQLite remains the recovery path for unfinished work.

Landlord owns the durable email database and serves its authenticated internal
email-history query on its private listener. HandPump serves the public API and
calls that query; it must use its own SQLite path and must not share Landlord's
database file. Set `LANDLORD_INTERNAL_TOKEN` to the same high-entropy value on
both components (at least 32 characters). In combined mode, the private endpoint
is automatically bound to loopback and the token is generated for that process.

For Scaleway Serverless Containers, attach Landlord and HandPump to the same
Private Network and enable Landlord's private endpoint. Set HandPump's
`LANDLORD_INTERNAL_URL` to the private endpoint shown in the Landlord container's
`private_endpoint` field, for example
`http://<landlord-container-id>.<private-network-id>.internal`. Disable Landlord's
public endpoint; keep the existing public domain routed to HandPump. Configure
Landlord's internal listener on the container's application port (default 8080).
The current single-container Docker deployment continues to use the default
combined command.

The application always connects to Firestore. For local development set
`FIRESTORE_EMULATOR_HOST` (and optionally `GOOGLE_CLOUD_PROJECT`). For production
leave `FIRESTORE_EMULATOR_HOST` unset. Credentials can be supplied in either of
these ways:

- Set `LAST_ORDERS_FIREBASE_CREDENTIALS_JSON` to the complete contents of a Firebase
  service-account JSON file, as a runtime secret environment variable.
- Leave that variable unset to use Google's Application Default Credentials,
  including `GOOGLE_APPLICATION_CREDENTIALS` pointing at a service-account JSON
  file (e.g. the same `cred.json` used by `firebase_sub`).

Setting both the JSON variable and a non-empty `GOOGLE_APPLICATION_CREDENTIALS`
is an error. An explicitly empty JSON variable, malformed JSON, a non-service-account
credential, missing required fields or an invalid RSA private key rejects startup;
the application does not fall back to other credentials. Errors do not include the
credential contents. The supplied credentials are shared by Firestore, API token
verification and optional admin Auth deletion. Emulator clients retain their
existing unauthenticated behaviour and Auth emulator safety checks.

When the public HTTP API is enabled, set `LAST_ORDERS_CURSOR_HMAC_KEY` to an
unpadded base64url encoding of at least 32 random bytes. The venue collection
stream signs its opaque resumption cursors with this secret. Keep the value
stable across restarts and identical across instances serving the same API.

`GOOGLE_CLOUD_PROJECT` overrides the Firestore project; otherwise production uses
the credential's project ID. Auth uses `FIREBASE_AUTH_PROJECT_ID` when set, then
`GOOGLE_CLOUD_PROJECT`, then the credential's project ID. Firestore emulator mode
retains its `last-orders-emulator` default project.

Production Firestore gRPC connections use IPv4 only by default to work around the
reported Nexaa IPv6 network issue. Set `LAST_ORDERS_FIRESTORE_FORCE_IPV4=false`
and restart the container to restore the SDK's normal IPv4/IPv6 selection when
testing the host's fix; no image rebuild is required. Set it to `true` or remove
the variable to restore the workaround. Empty or invalid boolean values reject
startup. Disabling the workaround permits IPv6 but does not guarantee it will be
selected. Credentials, TLS hostname verification and SDK retry behaviour are
unchanged; emulator connections retain their existing transport behaviour.

### Operational logs

The public HTTP server logs completed requests as JSON, including the matched
route pattern, method, status, duration and response body bytes. It does not log
request paths, query strings, headers or bodies. Server-sent event streams also
log when they open and, while writing, their cumulative body bytes at most once
every five minutes. Stream completion logs include the final byte count and the
number of active streams after disconnection. These byte counts exclude HTTP
headers, transport overhead and outbound connections, and are not equivalent to
container network traffic. Unmatched requests may have an empty or parent route.

The shared always-on projection runner logs watch opens and closes, including
stream name, outcome and duration; source failures are logged separately. These
events do not cover every Firestore connection or on-demand projection watch.
Scaleway Serverless Container logs can be viewed in the container's Logging tab
or Cockpit's Serverless Containers logs dashboard.

### Docker hosts with environment-only secrets

For hosts such as Nexaa where a secret file mount is not available on the chosen
tier, configure `LAST_ORDERS_FIREBASE_CREDENTIALS_JSON` in the service's runtime
environment with the full service-account JSON as its secret value. Leave
`GOOGLE_APPLICATION_CREDENTIALS`, `FIRESTORE_EMULATOR_HOST` and
`FIREBASE_AUTH_EMULATOR_HOST` unset for production, then redeploy/restart the service.

Paste the JSON itself, without surrounding shell quotes or base64 encoding. It may
be formatted across lines or compacted to one line using a JSON-aware tool. Keep
the standard `\n` escapes inside the `private_key` JSON string; do not replace them
with literal line breaks inside that string or double-escape them.

The application reads credentials in memory: no credential file, shell entrypoint
or Dockerfile change is required. Keep the SQLite database on the persistent
`/data` volume independently. Never put credentials in the image, Docker build
arguments, frontend variables, committed configuration or logs. Runtime environment
secrets remain accessible to anyone with sufficient container/platform privileges;
restrict access and rotate the service-account key if exposed.

### Release deployment

The `last_orders image` GitHub Actions workflow builds and pushes Last Orders
images to Scaleway Container Registry. Pushing a tag such as `last_orders-v1.2.3`
also deploys that version to the configured Scaleway Serverless Container after
the image push succeeds. The deploy job updates the container's image reference and requests a
redeploy; it does not run for branch builds or other tags. It waits for the
container to become ready before updating, after updating, and after requesting
the redeploy. Each wait is limited to five minutes; failed states stop the job.
Only container status is logged, not environment variables or secret hashes.

Configure these GitHub repository settings for the deploy job:

- Variable `SCALEWAY_REGISTRY_ENDPOINT`: `rg.<region>.scw.cloud/<namespace>`.
- Secret `SCALEWAY_API_KEY`: a Scaleway API key with permission to push images
  to that registry namespace.
- Secret `SCW_SECRET_KEY`: a Scaleway API key with permission to read, update
  and redeploy the target Serverless Container.
- Variable `SCW_CONTAINERS_REGION`: the container region, such as `fr-par`.
- Variable `SCW_CONTAINER_ID`: the target container UUID.

The image is addressed as
`<SCALEWAY_REGISTRY_ENDPOINT>/last_orders:last_orders-v1.2.3`. Ensure the
Scaleway container can pull that registry image. The container ID and region are
configuration, not secrets; keep the API key in the GitHub secret only.

Email uses the dummy client by default. Set `MAILTRAP_TOKEN` to enable Mailtrap,
or provide both `SWEEGO_TOKEN` and `SWEEGO_PROVIDER` to enable Sweego;
`SWEEGO_BASE_URL` is optional and defaults to `https://api.sweego.io`. Setting
both `MAILTRAP_TOKEN` and `SWEEGO_TOKEN` is an error.

### Reset a corrupted local database

For an explicitly destructive reset, set `LAST_ORDERS_RESET_DB=true` or pass
`-reset-db`. Before opening SQLite, the process deletes the configured `-db-path`
and its `-wal`, `-shm` and `-journal` sidecars. Missing files are harmless;
deletion errors stop startup. The reset is disabled by default and never happens
automatically in response to corruption. Firestore data is not deleted.

This discards all local state, including queued durable work, timers, delivery
recovery records, idempotency state and cached projections. Firestore projections
can rebuild, but pending work is not guaranteed to be recovered and external
actions may be replayed when local deduplication/recovery state is lost.

Stop every replica using this database before resetting it. Do not use a rolling
restart against a shared database that another replica still has open. If the
platform cannot provide exclusive access, ask support to stop the other replicas
or reset the volume during maintenance. This option does not solve shared-volume
SQLite corruption or coordinate replicas.

Remove the flag or environment variable immediately after recovery: while enabled,
it deletes the database on every process start, including health-check restarts.
No shell or filesystem access inside the container is required.

### Group discovery

Run the default Group bootstrap before starting Last Orders. Every runtime mode,
including standalone Landlord and HandPump, reads and validates the authoritative
Firestore `groups` collection before becoming ready. Startup fails if it is empty,
if any document has a missing or empty `name`, a missing or unsupported
`visibility`, or if two documents have the same exact-case name. Supported
visibility values are `public` and `private`; differently cased names are distinct.
Cached SQLite Groups cannot satisfy this startup check.

`GET /api/groups` supports anonymous requests and valid optional bearer tokens.
An invalid or expired supplied token returns `401`. The optional `name` query is
an exact, case-sensitive filter. Responses contain a `groups` array of `id`,
`name` and `visibility`; no matches return `200` with an empty array. The live
projection follows additions, updates and removals. Removing the final Group
after startup leaves the backend running and discovery returns an empty array.

This is deliberately an interim API: only public Groups are discoverable by any
caller, including authenticated callers. Private Groups are never returned, even
to members or administrators. This is narrower than the discovery and
authorisation design in ADR-011 and ADR-012; Group management, membership,
permissions, settings, Meet access and Group streaming are not implemented here.

### Build version

`GET /api/version` is unauthenticated and returns JSON with `tag`, `commit` and
`build` strings and `Cache-Control: no-store`. Published images use the `release`
build kind; local builds default to `development` and use embedded Git metadata
when available, including an optional boolean `modified`. Missing identifiers
are empty. Browser requests follow the configured API origin policy. This reports
the source build, not the container digest or service health.

### Container health checks

Configure the cloud service's HTTP probe to use `GET /healthz` on the application
port (default `8080`). It requires no authentication and returns `200 OK` with
the plain-text body `ok` and `Cache-Control: no-store`. `HEAD` is also supported.
Successful probes are not logged and do not create application work or query
Firestore, SQLite, email or push providers.

HTTP serving begins only after the initial notification, venue and Group
projections are ready and the application listeners have started. A successful
probe confirms that startup has passed those gates and HTTP is responsive, not
that background work is progressing or external dependencies are currently
available. The route is unavailable when HTTP is disabled with an empty
`-http-addr`.

Local projection persistence failures stop the application with an error, both
during startup and after readiness. They are not retried indefinitely as upstream
watch interruptions are. This does not make network-backed SQLite WAL storage safe.

Start with a 30-second probe interval, a 3-second timeout, three consecutive
failures before marking the container unhealthy, and a 60-second startup grace
period. Adjust the grace period to observed startup times. The image is
distroless and has no shell or `curl`; use a platform-managed HTTP probe rather
than a shell-based Docker `HEALTHCHECK`.

## Admin auth deletion

Admin auth deletion is disabled unless `ENABLE_ADMIN_DELETE_REQUESTS=true`.
When enabled, the normal Firestore listener handles pending requests. Dry-run
defaults to true; set `ADMIN_DELETE_DRY_RUN=false` and pass
`-enable-real-auth-delete` to permit the backend to call Firebase Auth. Real
deletion is never enabled by the one-shot evaluation option alone.

The frontend queues the request without deleting application data. In dry-run,
the backend logs the votes, attendance, messages, push endpoints, roles,
profiles and Auth account it would change. It does not change user data, write
an outcome, or record an idempotency key. The request remains pending and can
be evaluated repeatedly or picked up for real deletion later. Preview results
reflect the data at the time of each run; data may change before a real run.
Interrupted live deletion work is deferred while dry-run is enabled and
continues when live deletion is enabled again.

For a one-shot dry-run evaluation, set the enablement variables and use an
isolated Cellar database:

```powershell
$env:ENABLE_ADMIN_DELETE_REQUESTS = "true"
$env:ADMIN_DELETE_DRY_RUN = "true"
go run ./cmd/last-orders -db-path=./admin-delete-test.db -admin-delete-evaluate-once -http-addr=
```

The command scans eligible requests once and waits for processing before
exiting. Dry-run dispatches without idempotency and waits for its preview Cells;
live processing uses idempotency and waits for persisted terminal outcomes. If
the kill switch is paused, it enqueues nothing and exits with requests still
pending. Use `-run-for` to bound a run if a retryable dependency failure
prevents processing from completing. Once both real-delete gates are enabled,
pending requests are eligible for deletion without another confirmation. For
compatibility, previously persisted `dry_run_validated` requests are also
eligible and their existing audit evidence is retained.
For a destructive emulator test, additionally configure `FIREBASE_AUTH_EMULATOR_HOST`,
set `ADMIN_DELETE_DRY_RUN=false`, and pass both `-allow-auth-emulator` and
`-enable-real-auth-delete`. See
[`docs/cdd/0003-admin-delete.md`](docs/cdd/0003-admin-delete.md) for the full
request, safety-gate, and persistence contract.

## Runtime notification suppression

Admins can toggle **Silence notifications** on Diagnostics. The GUI writes
`config/diagnostics.SilenceNotifications`, a global boolean watched by Last Orders.
An absent document or field defaults to false. Invalid values or initial read
failures defer email and push submission; later watch failures retain the last known value
and retry. In-memory settings are thread-safe and selected once per attempt.

Two optional booleans in the same document default to false:

- `NotifyPollActorWhenSilenced`: permits live poll-opening email/push to the human
  creator and initial completion email/push to the human completer only.
- `KeepChatNotificationsWhenSilenced`: permits normal global and Meet Chat pushes
  (the persisted Meet chat scope remains `event`).

They are ignored when silence is off. Actor delivery respects existing personal
preferences, addresses and active endpoints; chat preserves membership, mute and
author-exclusion rules. Mailing-list emails and diagnostic tests remain silenced.
Live exceptions consume normal delivery quota and retain provider failure/recovery
behaviour. Actors have distinct personal email operations, preventing duplicate
personal delivery when the setting changes. Opening and completion actors may
be different users, and all eligible devices belonging to the actor are included.

React writes `createdByUid` with initial poll creation and `completedByUid` with
human completion. Rules bind these to the authenticated actor and keep creator
attribution immutable. Rescheduling and automatic completion clear completion
attribution. Legacy/automatic polls with no human actor and rescheduled completion
notifications have no actor exception. Attribution is carried in the durable
Truth, rather than inferred from the best-effort audit trail.

The direct React Firestore writer remains until the separate frontend cutover. Before
that cutover, full first-committed-completion protection across automatic, API and
React writers is not guaranteed; the HandPump API itself uses the same conditional
completion transaction as automatic completion and cannot be overwritten after commit.

When enabled, Sweego uses dry-run, Mailtrap uses its sandbox and dummy sends remain
dummy. Suppressed emails include test emails and bypass the poll-email delivery
allowance. The separate 10-per-day test-email request throttle is unchanged.

Push suppression covers notifications not permitted by those exceptions. Each eligible endpoint
is marked handled using the existing `Accepted` state atomically with delivery
cell completion, without calling the push service, consuming push tokens or
invalidating endpoints. Follow-up actions and test-push acknowledgements still
complete; `Accepted` and acknowledgements can therefore mean suppressed handling,
not actual delivery. Completed suppressed pushes are not replayed when the switch
is cleared. Existing live delivery and retry behaviour is unchanged.

Optional Mailtrap settings:

- `MAILTRAP_SANDBOX_ID`: positive integer sandbox inbox ID.
- `MAILTRAP_SANDBOX_TOKEN`: sandbox token; defaults to `MAILTRAP_TOKEN` when an
  inbox ID is configured. Credentials are never stored in Firestore.

Missing sandbox configuration, provider refusals and other suppressed-send
failures are logged and treated as handled without live fallback. Durable email
commits synthetic `suppressed:` acceptance records before the best-effort call,
so a crash may lose the sandbox send but cannot replay it live on restart. These
records and test-email acknowledgements do not prove delivery. Database failures
still prevent sending and are not ignored. Normal live recovery is unchanged.

The switch requires manual clearing and does not cancel already-selected live
sends. The old Python backend remains active. A GUI save confirms the
Firestore write, not observation by every backend instance. Deploy canonical
Firestore rules, updated Last Orders and then the GUI before relying on this
feature. Deploy rules first, the metadata-aware backend second and the actor-writing
GUI last. Enable exceptions only after all active Last Orders instances support
them. Durable email automatically adds a JSON metadata column to existing SQLite
databases; old requests default to no exception. No Firestore backfill, initial
configuration document or new index is required. Completed suppressed work is
never replayed by enabling an exception.

## Manual Venue Location backfill

The temporary `backfill-venue-locations` command is not run automatically. Deploy
the Location-aware Venue editor and stop or coordinate legacy Venue writers before
planning a backfill. Verify the Cambridge Location ID in the Firebase console or
through the Location API; the command never creates or guesses a Location.

Run a dry-run and review planned and refused Venue assignments:

```powershell
cd last_orders
go run ./cmd/backfill-venue-locations -project demo-pubnightpicker -location-id <active-location-id>
```

The command refuses unknown or tombstoned target Locations, active Venues already
assigned to another Location, reserved names, and active-name duplicates within
the target Location. Only after reviewing and resolving conflicts, and coordinating
Venue writes for the operation, run it with `-execute`. This writes only
`location_id` on planned unassigned Venue documents; it does not overwrite
existing assignments or Tombstoned Venues.

## Delivery rate limits

Poll emails share `email.send`, defaulting to 100 recipient attempts per day.
All push notifications share `push.send`, defaulting to 1,000 endpoint attempts
per day. Configure positive integer capacities with
`LAST_ORDERS_EMAIL_DAILY_LIMIT` and `LAST_ORDERS_PUSH_DAILY_LIMIT`; explicitly
empty, zero, negative or non-integer values reject startup. A mailing-list address
counts as one recipient, not the number of subscribers behind it.

Tokens reset at midnight in the application's timezone. Bulk email acquisition
is all-or-nothing; failed acquisitions consume nothing. Each provider retry
requires new tokens for the recipients still pending. Poll emails wait until the
daily reset when insufficient tokens remain. A batch larger than the daily
capacity logs an error and retries in 24 hours, remaining queued until its
capacity issue is resolved. Batches are not split. Mailtrap's separate maximum of
500 recipients per submission still applies, even if the daily capacity is higher.

Push delivery waits until reset or notification expiry, whichever comes first.
Provider recovery queries are not limited. Diagnostics email retains its separate
10-per-day admission allowance and existing drop-without-ack behaviour; its
submission retries do not consume poll email tokens.

Cellar persists deferred work and scheduling in SQLite, but token counts are
local process state: a restart restores the allowances, and separate processes
have independent limits. These are operational guards, not global quota or
security enforcement. See [docs/cdd/0010-rate-limiting.md](docs/cdd/0010-rate-limiting.md).

## Authenticated frontend API

`POST /api/ping` accepts a Firebase ID token, logs the verified UID and responds
synchronously without Firestore transport or Cellar work. Configure
`FIREBASE_AUTH_PROJECT_ID` to match the frontend and `LAST_ORDERS_ALLOWED_ORIGINS`
with the deployed frontend's exact HTTPS origin. Auth initialisation is skipped
when `-http-addr` is empty.

Optionally set `LAST_ORDERS_ALLOWED_PREVIEW_SITES=pubnightpicker` to allow HTTPS
Firebase Hosting preview origins such as `pubnightpicker--pr141-abc.web.app`.
This does not allow unrelated Hosting sites or bypass Firebase authentication.
Permanent origins remain configured through `LAST_ORDERS_ALLOWED_ORIGINS`.

For local emulator development use HTTP port 8081 and explicitly opt in with
`-allow-auth-emulator`; Firestore already uses 8080. Auth emulator acceptance is
not permitted implicitly. The existing `/log` route remains unauthenticated.

See [docs/authenticated-api.md](docs/authenticated-api.md) for the API contract,
local commands, security boundaries and deployment requirements. This API is
implemented only in Last Orders, not the Python backend.

See `docs/cellar-findings.md` for integration notes discovered while adopting Cellar.
