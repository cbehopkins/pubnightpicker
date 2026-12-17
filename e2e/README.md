# E2E Browser Journeys

End-to-end browser journeys for PubNightPicker use Cucumber.js and Playwright.
The supported E2E path runs the React application against fresh Auth and
Firestore emulators. Backend-tagged scenarios also run the combined Last Orders
binary with dummy email and push delivery. The retired Python notifier worker
is never started.

## Setup

### Prerequisites

- Node.js 20+ with npm (required by the Cucumber/Playwright browser journey)
- Python 3.12+ with Poetry (used by the emulator bootstrap utility)
- Firebase CLI (`npm install -g firebase-tools`)
- Java 25+ for the Firebase emulators (required by Firebase CLI 16+)
- Go as specified by `last_orders/go.mod`, with `GOTOOLCHAIN=auto` if needed
- The browser journey starts emulators on ports 8080 and 9099, plus Firebase hub
  port 4400, logging port 4500 and Firestore websocket port 9150. Vite uses 3000
  and Last Orders uses 8081. Test-only stream forwarders use 8083 and 8084;
  application-time journeys also use 8082. The selected group's ports must be free.
- For the browser journey: the React dependencies installed. Installing the E2E
  npm dependencies also installs the matching Playwright Chromium browser.

### Installation

```bash
# Install Node dependencies
cd react
npm ci
cd ..
cd e2e
npm ci
cd ..

# Install Python dependencies (via poetry in firebase_sub)
cd firebase_sub
poetry install
cd ..
```

## Running E2E Tests

### Via Consolidated Test Runner

```powershell
# From repository root (PowerShell)
./run-tests.ps1 -E2E              # E2E tests only
./run-tests.ps1 -All              # All test suites (Unit + Integration + E2E)
./run-tests.ps1 -Integration      # Integration tests only (default)
./run-tests.ps1 -Unit             # Unit tests only
```

### Browser journeys

The [Last Orders implementation plan](docs/last-orders-implementation-plan.md)
tracks the implemented orchestration, recurrence and voluntary push opt-in
milestones, and the later delivery-evidence, notification, email-history,
diagnostics and deletion phases.

From `e2e/`, run `npm ci` to install dependencies and Chromium, then run:

```bash
npm run test:journey
```

The default command (also `npm test` and root `./run-tests.ps1 -E2E`) runs the
two standard groups sequentially. Real Auth deletion is an opt-in acceptance
run and is not included in the default command:

| Group | Cucumber selection | Infrastructure |
| --- | --- | --- |
| Frontend/API | `not @last_orders` | Fresh emulators, Vite and Last Orders |
| Backend-dependent | `@last_orders` | Different fresh emulators, Vite and Last Orders |
| Account deletion (opt-in) | `@last_orders and @account_deletion` | Fresh emulators, Vite and Last Orders with real Auth deletion enabled only for this group |

Frontend/API scenarios fulfil the default Group discovery request at the
browser boundary with a synthetic public `ampubnight` Group. This fixture is
installed for every actor context and also fulfils the synthetic Group's
self-join `PUT` requests. It does not intercept other API requests.
Backend-dependent scenarios use the real Group API and the Group created by
the emulator bootstrap; their discovery requests are never intercepted.

The poll-lifecycle journey asserts that Bob and Claire acquire membership
through the frontend without privileged membership seeding. It also removes
only Bob's membership, clears his local membership-success entry to simulate a
cache miss, reloads his signed-in browser, and verifies that the frontend
rejoins through Last Orders before continuing to voting and attendance.

Both standard groups must discover scenarios. A build, startup, scenario or cleanup
failure fails the command rather than skipping a group. Select
`npm run test:journey:account-deletion` to run the separate account-deletion
acceptance journey, or `python run_gherkin_e2e.py --group all` to explicitly run
all groups. In the default
`group` lifecycle, Last Orders is built before services start and runs once for
each backend-dependent group, using a temporary SQLite database. Emulator data
is not imported, exported or reset between scenarios in this shared lifecycle.
Fixture reads and writes through `withEmulatorAdmin` use a rules-disabled
Firestore emulator context after verifying the demo project and loopback
addresses. API calls in the same fixture use an authenticated emulator user;
browser clients do not bypass Firestore rules.

Shared journey Venue setup waits for each uniquely named Venue to appear in the
public list API after its Firestore write. Active Polls reads a Venue snapshot
on entry rather than streaming later additions, so fixture writes alone are not
a readiness barrier for the backend's Venue cache.

The initial poll-history floor is UTC today; expected recurrence dates use
Europe/London. A London midnight crossing explicitly fails the recurrence
scenario so it can be rerun with fresh data.

Focused developer commands, from `e2e/`:

```bash
npm run test:journey:frontend
npm run test:journey:last-orders
npm run test:journey:account-deletion
npm run test:journey:last-orders -- --name "monthly Event"
npm run test:journey:last-orders -- --lifecycle scenario --name "monthly Event"
npm run test:harness
npm run test:support
```

The default `group` lifecycle keeps the shared frontend-only and backend-dependent
groups above unchanged. Use `--lifecycle scenario` with `--group last-orders` to
run each selected backend-dependent scenario in its own lifecycle. The optional
`--name` expression selects scenarios as in the shared command; if omitted, every
backend-dependent scenario is run separately. Each scenario starts fresh Auth
and Firestore emulators, bootstraps the demo admin, and starts a new Last Orders
process with its own temporary SQLite database before running Vite and Cucumber.
The Last Orders binary is built once and reused; running processes, emulator
data, scheduling state and idempotency records are not reused. This lifecycle
uses the ordinary system-time backend and does not require the clock-control
endpoint. Services and temporary state are cleaned up after each scenario,
including startup errors, failures and interruption. Scenario scratch data is
deleted before the next selection starts. Cucumber test failures are recorded
while later selections run in fresh lifecycles; startup errors and interruption
stop the remaining selections. Per-scenario logs and Cucumber results are
written under `e2e/artifacts/<run>/last-orders/scenario-NNN/`.

The E2E-only Vite configuration sends application-wide streams through port
8083 and other streams through 8084, while ordinary requests stay on 8081.
Both loopback forwarders connect to the same Last Orders process and are owned
and stopped by the runner. This avoids the browser's HTTP/1.1 connection limit
in common journeys; it does not simulate HTTP/2 or guarantee unlimited tabs.
The opt-in local development command `npm run dev:streams` also reserves ports
8083 and 8084, so it cannot run alongside the E2E runner. Ordinary `npm run dev`
and production frontend configurations are unchanged.

Time-controlled backend scenarios are separately tagged `@application_time`.
Run them with `--group last-orders --application-time`; this selects only those
scenarios, builds with the Go `e2e` tag, and forces the fresh per-scenario
lifecycle. Each process receives a frozen initial instant and a loopback clock
endpoint on port 8082. The initial poll-processing floor is the supplied
instant's London date minus one calendar day, so catch-up fixtures remain in
scope; startup evidence verifies both the exact initial instant and floor.
Time-driven journeys wait for the startup autocomplete discovery record before
creating fixtures, then use correlated backend evidence and authenticated
emulator reads for outcomes. `waitForValue` and backend-evidence waits use
real-time 20-second bounds; advancing the application clock only acknowledges
scheduler notification and never substitutes for waiting on business results.
In a Cucumber step, call
`this.advanceApplicationTime("2026-07-04T16:00:00+01:00")` to advance that
process's clock. Its acknowledgement confirms scheduler notification only;
assert business outcomes through their normal observable interfaces. The
ordinary journey path stays untagged and ignores E2E clock settings.

The harness checks use standard-library Python `unittest`; support checks use
Node's built-in test runner. Discovery runs before services start. CI runs both
checks and the default browser command, not just one tag group.

The `postinstall` hook installs the browser required by the local Playwright
version. If npm lifecycle scripts were disabled or the browser cache was removed,
run `npm run install:browsers` from `e2e/`. The root dependency updater runs this
step explicitly after E2E npm updates, even though it disables other lifecycle
scripts.

The journey uses a fresh, empty emulator database (no import) with project ID
`demo-pubnightpicker-journey`. It creates `journey-admin@test.local` with the
bootstrap CLI and an E2E-only password, opens the homepage, signs in, and checks
that the administrator can reach My Preferences. Firestore and Auth use the
ports already configured by the React app (8080 and 9099). The runner refuses
occupied ports rather than reusing or terminating another service. On Windows,
each owned process tree is enclosed in a kill-on-close Job Object; POSIX uses
process groups and requires `ps` to wait for live descendants after signalling
the group, even if its launcher has already exited. Zombies are treated as
terminated because their resources have been released. Cleanup stops and waits for backend/frontend children before
their emulators, including on failure or interruption. It never kills a
process merely because its name or port resembles an emulator.

POSIX port probes use `SO_REUSEADDR` so completed TCP connections in `TIME_WAIT`
do not make a stopped service appear to be running. Active listeners are still
rejected. Windows probes do not enable address reuse because Windows permits
reuse over active listeners.

Children receive allowlisted OS/tool settings and explicit demo configuration,
not inherited credentials or provider/deployment settings. An E2E Vite wrapper
also disables developer env-file loading. The backend uses explicit loopback
Firestore/Auth endpoints and Auth-emulator permission, a generated cursor key,
dummy push, and dummy email verified from structured startup evidence. Admin
deletion stays disabled and dry-run stays enabled outside the account-deletion
group. The default E2E command never runs that group. The opt-in group enables
real Auth deletion only for the isolated Auth emulator and still supplies no
backend VAPID private key or real-delivery configuration.

The runner discovers all `features/**/*.feature` files. The chat-permissions
journey registers Alice through the UI, checks that she has no Chat Page link,
and signs the bootstrapped admin into a separate Playwright browser context.
The admin finds Alice in Manage Users and grants Can Chat on her user-detail
page. Alice's existing session must then show the Chat Page link and open chat,
without a reload or another login. Each scenario gets a new browser, and named
actors have isolated browser contexts. Alice uses a unique email address so
the journey does not depend on other scenarios' accounts; emulator data is
fresh per run, not reset between scenarios.

The `@last_orders` poll-lifecycle journey keeps Bob, Claire and the admin in
separate browser contexts. Bob and Claire register through the UI, and the admin grants both
Can Add/Delete Poll Pubs, Can Create/Delete Poll and Can Chat; only Claire
receives Can Complete/Reschedule. After Bob creates the poll through the UI,
the admin opens Logs and verifies exactly one creation audit row for that poll,
with its date and Bob's display name. Bob adds two pubs and a restaurant to
tomorrow's poll. Claire votes for the pubs, then makes explicit Pub and
restaurant attendance responses while Bob changes and withdraws his independent
Any-Venue response. Emulator reads verify that the standing response is stored
separately and does not overwrite Venue responses. Claire completes the poll
with the restaurant selected; Current Meets verifies Pub inheritance, explicit
overrides, restaurant isolation and fallback after a Venue exception is
withdrawn. The two members then exchange messages in global chat and Meet Chat,
verify that messages remain in their intended scope, and reopen Meet Chat to
check persistence. Meet Chat retains the persisted `scopeType: "event"` value.
Vote totals are checked without granting Can Show Voters or administrator
access to either member.

The `@last_orders` winning-statistics and autopopulate journey seeds completed
history for the default Group plus a separate-Group control, then checks the
winning-statistics page's visible counts and latest dates against that history.
Bob receives candidate-add permission and triggers autopopulate from Active
Polls. The journey checks the backend audit records carry Bob's authenticated
UID, then a separately signed-in admin opens Logs and verifies all three add
rows show Bob as the actor.

Only the venue catalogue is seeded directly: one foodless main pub, one
food-serving pub and a restaurant,
using the Firebase Web SDK authenticated as the bootstrapped admin against the
emulators. Unique venue names and account emails keep the fixture separate
from other scenarios. The restaurant verifies that the Pub filter excludes
other venue types and provides the completion restaurant choice. Other journey
fixtures keep their food-serving defaults. The journey uses a poll date that cannot collide
with recurrence-generated polls, then verifies Last Orders mirrors the
completion request before the browser completes the poll. It does not test
email or push delivery.

The `@last_orders` venue-management outline runs independently for Pub,
Restaurant and Event. Two members register through the UI and receive Can
Manage Venues from the admin. One creates a venue; the other edits its name,
address, website, map, notes and attributes through Last Orders. The creator
sees the renamed venue without reloading, and both members reopen the saved
details. The second member also corrects the venue type (Pub to Restaurant,
Restaurant to Event, or Event to Pub), preserving the venue's identity. Type
filters and the poll picker must reflect the correction. Restaurant food
availability is implicit rather than an editable checkbox. Banned venues
remain manually selectable with a warning. The creator also receives poll
creation and venue-selection permissions to check the picker using a temporary
poll, which is deleted afterwards. The editor then soft-deletes the venue and
the creator sees it disappear without reloading. Venue data is created
entirely through the UI with unique names. The separate `@last_orders`
recurrence feature registers its own actors and creates Event Venues entirely through the UI.
It verifies calculation and another member's edit of a monthly occurrence
beyond the poll-creation window, then independently verifies a weekly Event
Venue due tomorrow materialises a Meet with votes and attendance. Read assertions use the
authenticated emulator SDK and correlate by venue ID and occurrence date;
computed results are never seeded. These scenarios do not prove restart/replay
idempotency or notification delivery.

The `@last_orders` chat-push feature covers global and Meet Chat messages sent
through the UI. Before sending, it waits for structured backend evidence that
each synthetic user's chat preferences and endpoint have been committed to the
notification projection. After sending, it waits for a correlated message
processing record before asserting dummy push submissions and exclusions. The
checks include author exclusion, global opt-out, Meet Chat opt-out, Meet
participation and a per-Meet mute. The legacy `event_chat` preference and
`event_chat_muted_poll_ids` projection names remain unchanged. Backend evidence
contains synthetic user IDs and endpoint IDs only, not endpoint URLs or subscription keys. These tests
verify backend submission to the dummy transport; they do not prove delivery to
the browser or display by the operating system.

The separate `@last_orders` poll-push feature creates and manually completes a
poll through the UI. Five members cover both poll categories enabled, opens
only, completions only, neither category, and push disabled with an inactive
endpoint. Exact recipient and payload assertions include the opted-in poll
actor and a non-voter. The poll-reschedule-push feature independently verifies
a main-venue change, adding a restaurant without changing the main venue, and
changing only the restaurant meetup time. Reschedules use completion preferences.
Poll auto-completion and manual-completion reminder pushes are not covered.

Before each poll action, these journeys wait for committed backend projection
evidence for the members' poll preferences and endpoint states. Manual completion
requires a matching notification request/acknowledgement; an unacknowledged
browser warning is dismissed, never accepted. Push assertions wait for the
backend-written `push` key in `open_actions` or `comp_actions`, which follows
terminal delivery processing, then compare all dummy submissions for that poll
against the cumulative expected endpoint/payload set. This checks exclusions
and unexpected repeat submissions without fixed sleeps. Each scenario disables
its members' push subscriptions through the UI and waits for projection evidence,
so those accounts do not receive pushes from later scenarios sharing the emulator.
These journeys verify dummy submission only, not provider or browser delivery.

The `@last_orders` poll-email and poll-reschedule-email features cover the same
UI-created polls, manual completions, venue changes and independent restaurant
and meetup-time changes through the dummy email client. Four members cover both
email opt-ins, opens only, completions only and neither. Each saves a synthetic
notification address distinct from their login email; personal messages must go
to that address, including the opted-in actor and a non-voter. Completion and
reschedule assertions also require exactly one mailing-list copy without a
personal unsubscribe link. Personal copies include the recipient's unsubscribe
URL. Subject templates and variables, rendered content, independent preferences
and cumulative submission counts are checked. Push remains disabled for these
members, and email preferences are disabled through the UI before each scenario
ends. Auto-completion email is not covered.

Email assertions wait for the backend's `email` action marker and, on completion
or rescheduling, its separate `pemail` marker. Dummy-only preparation records
join the poll's idempotency token and subject variables to the durable message
ID in each `dummy email sent` record; preparation alone is not delivery evidence.
Suppressed/dry-run submissions fail these assertions. No real email provider,
SMTP server or mailbox is contacted, even for the mailing-list recipient.

The frontend-only push feature covers allowed permission and saved categories,
denied permission, and disabling push, with fresh accounts in each scenario.
It checks that no permission request or subscription occurs before clicking
Enable Push, and verifies the app's persisted preference and endpoint documents
after enabling, saving, revisiting and disabling.

Every browser context installs a test-only permission/PushManager fixture before
application scripts. Unconfigured actors default to denying permission. The
fixture preserves real local service-worker registration and all application
Firestore writes, but supplies observable synthetic subscriptions instead of
contacting browser push services. Attempts to contact the synthetic delivery
endpoint are blocked and fail the push assertions.

The runner reuses one generated **public-only test VAPID key**; it does not
generate a new VAPID pair per scenario or keep a VAPID private key. Per-actor
`p256dh` and `auth` values are synthetic subscription encryption keys, not VAPID
credentials. They distinguish browser endpoints and exercise serialisation.
These tests do not establish native permission-dialog behaviour, VAPID signing,
provider delivery or OS notification display. Production VAPID key rotation is
not part of this fixture.

## Debugging

The runner reports progress and the per-run `e2e/artifacts/<run>/<group>/`
directory. It contains discovery and Cucumber JSON reports, failure screenshots
embedded in the latter, and backend stdout JSON Lines plus separate stderr for
the backend group. Backend failure output includes bounded log tails. Artifacts
are ignored by Git; CI retains synthetic failure artifacts for seven days.

The E2E emulator UI is disabled. Local logs and artifacts contain synthetic
journey users and generated subscriptions only; do not introduce real identities
or provider credentials into fixtures.

## Troubleshooting

### Emulator fails to start
- Check whether ports 8080, 9099, 4400, 4500, 9150, 3000 and (for backend) 8081
  are occupied.
- Stop only the emulator process that you started; the runner refuses occupied
  ports and cleans up its own emulator process group on exit.

### Poetry bootstrap fails
- Ensure Poetry is installed and the `firebase_sub` environment is installed.

### Last Orders fails to start
- Check the reported backend stderr artifact and Go prerequisites. Backend
  startup failures are errors, never successful skips.
- The runner supplies its own temporary database, poll-history floor and cursor
  key. Do not work around failures with production env files or credentials.
