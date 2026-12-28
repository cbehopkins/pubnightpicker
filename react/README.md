# Pubnight picker

## Setting Up Firebase

To develop this app using your own Firebase database, follow these steps:

1. **Create a Firebase Project:**
   - Go to the [Firebase Console](https://console.firebase.google.com/).
   - Click on "Add project" and follow the instructions to create a new project.

2. **Add a Web App to the Firebase Project:**
   - In the Firebase Console, go to the project you just created.
   - Click on the gear icon next to "Project Overview" and select "Project settings".
   - Scroll down to "Your apps" and click on the `</>` (Web) icon to add a new web app.
   - Register the app and Firebase will provide you with a configuration object containing your API key and other necessary values.

3. **Update the `.env` File:**
   - Copy the configuration values provided by Firebase.
   - Open the `.env` file located in the `react` directory.
   - Replace the existing values with your new Firebase configuration values. The `.env` file should look like this:

```properties
VITE_FIREBASE_API_KEY="your-new-api-key"
VITE_FIREBASE_AUTH_DOMAIN="your-new-auth-domain"
VITE_FIREBASE_PROJECT_ID="your-new-project-id"
VITE_FIREBASE_STORAGE_BUCKET="your-new-storage-bucket"
VITE_FIREBASE_MESSAGING_SENDER_ID="your-new-messaging-sender-id"
VITE_FIREBASE_APP_ID="your-new-app-id"
```


## Development Servers

Do all of this under the react directory.
The browser uses Firebase Authentication for sign-in and Last Orders for
application data. Start Last Orders as well as the Firebase emulators; the
browser does not initialise the Firestore client SDK. The checked-in Firestore
rules deny all direct client reads and writes; Last Orders and other trusted
server SDKs use IAM instead. Production retains its deployed rules until an
authorised release deploys the new rules.

In one terminal, start the Vite dev server:
```
npm run dev
```

(`npm start` is still an alias, but `npm run dev` is the standard Vite command.)

For local Last Orders development over HTTP/1.1, an opt-in command separates
long-lived SSE streams from ordinary API requests:

```
npm run dev:streams
```

This command runs Vite and two loopback-only forwarders together. Permissions,
public profiles and Venue streams use port 8083; other streams use port 8084.
Ordinary API requests still use `VITE_LAST_ORDERS_API_BASE_URL`, which must be a
loopback HTTP URL in this mode and defaults to `http://localhost:8081`.
Start Last Orders and the emulators separately as usual. Ports 8083 and 8084
must be free; the E2E runner also reserves them and cannot run alongside this
mode. Stopping Vite stops the forwarders. Normal `npm run dev` and production
builds are unchanged. The split supports common single-tab journeys, not an
unlimited number of tabs or streams.

In another terminal, start the Firebase emulators:
```
npx firebase-tools emulators:start --import=./db_dir
```

See [the SSE subscription audit](docs/sse-subscription-audit.md) for current
stream lifetimes and possible longer-term reductions.

or to create from fresh:
```
npx firebase-tools emulators:start
poetry run firebase_sub\cli\bootstrap.py create-admin --email admin@example.com --password password123
```
which will create an admin user with the specified email and password

Export on exit
```
npx firebase-tools emulators:start --import=./db_dir --export-on-exit=./db_dir.
```

You should now be able to develop without affecting the production database.

## Tests

From `react/`, run `npm test` for the unit-test watch mode or `npm run test:unit`
for a one-shot unit run. These tests use mocked Firebase behavior and do not
start emulators.

The unit configuration ignores local env files and forces an empty Firebase API
key. Mock Firebase-backed dependencies explicitly so local configuration cannot
hide accidental Firebase initialisation. This also applies to the repository's
`./run-tests.ps1 -Node` and `-All` commands.

The unit suite uses at most four workers to limit concurrent jsdom memory and
CPU contention. Individual tests retain Vitest's default timeout.

Firestore security-rule tests are named `*.rules.test.js` and run separately:

```
npm run test:rules
```

This command starts a Firestore emulator for the duration of the rules tests
using `firebase.test.json`, then shuts it down. It uses demo project IDs and the
dedicated test port, so it does not connect to a live Firebase project. Run both
suites with `npm run test:ci`; CI does this before deploying Hosting.

If you want the data to persist, while the emulators are running, run this in another terminal:
```
npx firebase-tools emulators:export ./db_dir
```
This will save the current state.

## Auth Troubleshooting (Unauthorized Domain)

If you see an unauthorized-domain error during sign-in:

1. Make sure you are running the app on `localhost` or `127.0.0.1`.
2. This app now uses Firebase emulators by default in local dev.
3. Google popup sign-in is disabled while the Auth emulator is active.

For local emulator login, use email/password accounts from the imported emulator data.

If you need to test Google popup sign-in against your real Firebase project instead:

1. Add this to your `.env`:
```properties
VITE_USE_FIREBASE_EMULATORS="false"
```
2. In Firebase Console -> Authentication -> Settings -> Authorized domains, add:
   - `localhost`
   - `127.0.0.1`

## Deployment
Deployment is now handled by the github runners.
PRs get a temp URL generated that allows you to test it

## Last Orders API Diagnostics

The admin diagnostics page includes **Ping Last Orders**, which contacts the Go
backend directly using the signed-in user's Firebase ID token. It displays the
UID verified by the backend, authentication refusal, timeout or connection errors.
It does not use Firestore as the request/response transport or contact the Python
backend.

**Push Diagnostics** also uses the authenticated Last Orders API and is
authorised by the backend for global administrators. The server targets only the
verified caller's eligible endpoints. Results distinguish push-service
acceptance, notification-setting suppression and no eligible endpoints; service
acceptance does not confirm that a browser displayed a notification. The control
retains its five-second countdown and supports retry after an error or timeout.

The Meet completion modal runs the same authenticated API connectivity check when
it opens. If the check times out or fails, completion requires the user's choice
to continue or cancel. This check does not establish whether Meet notifications
were processed; backend Meet notification processing remains independent.

Ordinary Last Orders API requests that remain pending for ten seconds show a
connection warning. The warning clears when the request settles and does not
cancel it. A slow write may still succeed. The administrator diagnostics panel
also shows the last API protocol observed in the current browser tab, or
`unknown` when timing information is unavailable. The observed protocol and a
slow request are diagnostic clues, not proof of connection exhaustion. No
protocol diagnostics are sent to the backend.

Build version diagnostics separately display the frontend build and the running
backend identity from the public `GET /api/version` endpoint. The former expected
identity comparison with Firestore `config/deployment` is retired; this display
does not validate the intended deployment identity, image digest or service
health. It does not replace or affect **Ping Last Orders**.

Set `VITE_LAST_ORDERS_API_BASE_URL` before building. It defaults to
`http://localhost:8081` for development; production must set the deployed backend's
HTTPS URL. The value is public configuration, not a secret. Keep backend
service-account credentials out of frontend environment variables.

The backend's Firebase project must match `VITE_FIREBASE_PROJECT_ID`, and its
origin allowlist must include this frontend's exact origin. Local Vite uses port
3000. See [the authenticated API guide](../last_orders/docs/authenticated-api.md)
for emulator commands, production configuration and token-verification limits.

For GitHub-hosted builds, set the repository Actions variable
`VITE_LAST_ORDERS_API_BASE_URL` to the backend HTTPS URL. Both live and preview
hosting workflows pass it into the build. Allow preview origins individually or
set `LAST_ORDERS_ALLOWED_PREVIEW_SITES=pubnightpicker` on the backend to allow this
Hosting site's HTTPS previews. An unset API URL retains the localhost default.

## Default Group Discovery

The frontend requires Last Orders to be running and the Firestore `groups`
collection to contain exactly one public Group named `ampubnight`. On each
application load it requests `GET /api/groups?name=ampubnight` before entering
the existing application. Missing or duplicate results and backend request
failures block entry and show a retry option. The resolved opaque Group ID is
kept in memory only, so a fresh load discovers it again.

After authentication resolves, the frontend ensures the signed-in user belongs
to that discovered Group through the authenticated, idempotent
`PUT /api/groups/{group_id}/members/{user_id}` endpoint. This also runs for
restored sessions and account changes. Anonymous browsing remains available;
signed-in routes wait for membership enrolment before becoming available.
Failed or timed-out enrolment shows a retry option rather than allowing Group
actions to fail later. Automatic enrolment applies only to the discovered
default Group, not to all public Groups.

After a successful enrolment, this browser remembers it for 30 days, scoped to
the signed-in user and discovered Group ID. A fresh entry skips the startup
membership request; missing, expired, or unavailable browser storage follows
the normal enrolment flow. If an attendance change is rejected specifically
because Group membership is missing, the frontend clears that entry, attempts
to rejoin once, and retries the change once. Other permission denials are not
retried. The cache is only a startup optimization: Last Orders continues to
authorize protected operations. Clearing browser data or using another
browser/device causes normal enrolment on that browser.

Deploy the Last Orders self-join endpoint and its
`group_membership_required` attendance error before deploying this frontend.
Existing users acquire membership on their next authenticated application
load; no bulk membership migration is required. Self-join grants membership
only and does not change existing role or permission grants.

For local development, use Last Orders with a demo-project emulator and seed the
default Group before opening the frontend. Current Meets reads the resolved
Group's completed Meets dated today or later in Europe/London. Active Polls
reads the same Group's voting-open Meets regardless of scheduled date; London
midnight alone does not change that view. Meets without a `groupId` are excluded
from both. Complete the existing-Meet migration before relying on Group-scoped
Meet views. New Meets created by the frontend and Last Orders Event Venue
recurrence receive the resolved Group ID in their initial Firestore write.
Voting and attendance reads use the authenticated Last Orders API. Raw vote
documents are backend-owned state and are cleaned up through the trusted account
deletion workflows.

For per-Group auto-completion rollout, manually set `automatic_meet_completion_schedule` on each existing Group that should run it. The sole existing Group may use the default `{ "frequency": "daily", "interval": 1, "time": "16:00", "timezone": "Europe/London" }` schedule. A missing schedule or JSON `null` disables auto-completion for that Group; this is not an automated database migration and saving or removing the schedule must not run discovery immediately. Verify edited, cleared and retained schedules through the emulator/unit suites and restart the backend to check timer reconciliation.

For rollout, complete the one-off migration of existing Meets and deploy both
writer changes before allowing Meet creation to resume. This implementation
does not authorise production migration or deployment. A gap between migration
and writer deployment may require a separate catch-up migration, outside this
work.

Voting and attendance remain separate from Meet writes. Voting snapshots,
mutations, live updates and current-user export use Last Orders. Firestore keeps
the existing `votes/{meetId}` shape as backend-owned state. Attendance
snapshots and live updates use authenticated Last Orders reads and a bounded
Group stream. Per-Venue status, ETA and withdrawal actions use Last Orders and
require true membership in the Meet's Group. Existing bulk UI actions compose
those caller-owned endpoints. The checked-in rules deny direct client access to
vote and attendance documents.
The browser no longer participates in account-deletion vote cleanup.

## Attendance Compatibility Rollout

Deploy Last Orders and the API-backed React frontend before deploying the
checked-in deny-all rules. The maintainer manages the compatibility period;
older open browser sessions must restart after the rules cutover. Legacy records
remain available to the backend and are not changed by the rules. Deploying the
rules is a separately authorised operation; local verification does not deploy
rules or change production data.

Venue attendance controls show a saving state while a write is pending. Failed
or timed-out writes are logged and trigger a snapshot refresh; the displayed
attendance continues to follow the API and stream.

## Firestore Index Drift Check

To catch index drift before deploys, run:

```
npm run check:firestore-indexes
```

This compares live Firestore indexes in the configured Firebase project with
`firestore.indexes.json` and fails on drift.

CI also runs this check in `.github/workflows/firestore-index-drift.yml`.
Set the GitHub Actions repository secret `FIREBASE_TOKEN` so the job can read
indexes from Firebase.

## Meet Route Rollout

Current Meets, Past Meets and Meet Chat use `/current_meets`, `/past_meets` and
`/chat/meet/:meetId`. The replaced `/current_events`, `/past_events` and
`/chat/event/:pollId` routes are not retained; previously sent links using those
routes may stop working. The frontend and Last Orders are released independently,
so notification links can temporarily fail while their versions differ.
Coordinate releases so the frontend and link-producing backend are updated
together. Poll-opening links continue to use `/active_polls`.

## Admin Stats Pages

Admin users can access statistics from the Past Meets page.

Two routes are currently available:

1. Winning Venue Stats (`/stats/winning_venues`)
   - Shows the most and least often selected winning venues from completed polls.
2. Attendance Venue Stats (`/stats/attendance`)
   - Shows the highest and lowest attendance confirmation totals by venue.
   - Any-Venue attendance is counted toward eligible main Venue candidates, never restaurants.

Both pages use the same page-level controls:

- `N` = number of venues to show in each list (`limit` query param)
- `M` = time window in years (`years` query param)

Defaults are:

- `N = 5`
- `M = 1`

The settings are stored in the URL query string so a view can be bookmarked or shared.

## Autopopulate Specification

The authoritative autopopulate behavior contract is documented in:

- `docs/autopopulate-contract.md`

## PWA Icon Generation

PWA app icons are generated automatically as part of the normal build flow.

- `npm run build` runs `prebuild`, which runs `npm run generate:icons`.
- The generator script is `scripts/generate-pwa-icons.mjs`.
- Generated files are written to `public/`:
   - `icon-app-192-v2.png`
   - `icon-app-512-v2.png`

If you update `public/app_logo.png` and want to preview icon changes without a full build, run:

```
npm run generate:icons
```
<!-- # After Changes to deploy it
npm run build  
firebase deploy -->
