# CDD: Chat API

**Status:** Implemented
**Date:** 2026-12-01
**Related:** [API Architecture](../adr/0012-api-architecture.md);
[Global Change Tracking and Opaque SSE Cursors](0014-sse-cursors.md);
[Reusable SSE Stream Prototype](0017-sse-stream-prototype.md);
[On-Demand Meet Projections](0019-on-demand-meet-projections.md);
[Voting API and Cache](0023-voting-api-cache.md);
[Account Data Export](0021-account-data-export.md);
[OpenAPI](../pubnightpicker-openapi-v1.yaml)

## 1. Purpose and Scope

Move global and Meet chat reads and writes from React to Last Orders. The API
owns chat authorisation, message representations, pagination, posting, deletion
and live updates. Firestore `messages` remains authoritative. All browser
chat operations use the API; backend reads may use a bounded, on-demand local
projection or query Firestore. This design does not change chat notification
processing or retain a cache of the whole message history.

The current UI cannot access messages older than the newest 50. Paginated
history fixes that limitation as part of the chat experience. Account export
and deletion are separately owned backend paths that also touch messages; see
[CDD-0021](0021-account-data-export.md) and [CDD-0003](0003-admin-delete.md).
Their remaining frontend Firestore access must be removed or explicitly
retained as part of cutover planning.

## 2. Resource Scope and Representation

A public chat scope is the pair `(scopeType, scopeId)`:

- Global chat: `scopeType = "global"`, `scopeId = "main"`.
- Meet chat: `scopeType = "meet"`, `scopeId = <Meet ID>`.

The backend maps the public `meet` type to the existing Firestore `event`
scope type. Existing message documents and notification processing retain their
stored representation. Every operation identifies both parts of the scope;
omission must never silently select global chat. A proposed route shape is
`/api/chat/{scope_type}/{scope_id}/messages`, with a corresponding `/stream`
resource. Route names may be adjusted in OpenAPI without changing the scope
requirements.

A Meet chat requires an existing Meet. A missing Meet returns `404`; its
existence does not imply a Group membership check. If a Meet is deleted while
its chat is open, reset and close its streams; subsequent requests return `404`.
Deleting a Meet does not itself delete its message history.

The API representation is independent of Firestore documents and includes the
message ID, author UID, text, stored display name, creation time and any other
fields the UI needs. Author UID supports ownership and avatar presentation;
the server never accepts it as proof of the caller's identity. Preserve
existing message names rather than changing past messages when a profile is
renamed. Legacy message fields must be mapped deliberately rather than exposed
as the API contract.

## 3. Authorisation

Require a verified Firebase ID token and `canChat` for every chat API request,
including reads, streams, posts and deletes. Global administrators inherit
all application permissions, including `canChat` and
`canDeleteAnyMessage`; they do not need separate role grants. Frontend role
checks are presentation only.

A caller with chat permission may delete their own messages. Deleting another
user's message additionally requires `canDeleteAnyMessage`, including through
inherited global-administrator authority. Ownership comes from the verified
UID and stored message, never a caller-supplied UID.

This changes the chat API boundary from the current Firestore rules, which also
allow a user without `canChat` to access their own messages. Separately owned
account export and deletion operations retain their required authority and must
not depend on chat UI permissions. Meet chat uses the same chat policy as
global chat; this design does not add Meet or Group membership checks.

Recheck relevant authorisation for each HTTP request and stream connection,
following existing authorisation and stream invalidation conventions. Role
revocation resets and closes affected streams with the generic `view_reset`
behaviour.

## 4. Page API and History

The messages endpoint returns a bounded page in chronological display order.
The first page contains the newest 50 messages; subsequent pages continue
towards older messages. The response includes messages and an opaque
`next_cursor`, absent or null when no older messages exist. Page size has a
server-defined maximum and cannot be increased without bound.

Order by creation time and document ID as a stable tie breaker. The versioned,
integrity-protected cursor binds the ordering boundary to the exact public
scope and page contract. A cross-scope, malformed or unsupported cursor returns
the standard `400 invalid_cursor` response. Continue from the ordering values,
not an offset, so timestamp ties and newer messages do not shift older-page
boundaries. Cursor opacity is an API contract, not encryption: signed payloads
may be decoded and must not contain secrets. Clients must not interpret them
or depend on their storage representation.

The first page and stream read the same local projection. Older pages are
queried from authoritative Firestore by the backend, not from a retained
history projection. Establish whether an older page exists without retaining
the entire history in the projection. Use `Cache-Control: no-store`. Pagination
cursors and SSE synchronisation cursors have distinct contracts and are not
interchangeable.

Older pages are snapshots, not live subscriptions. Deletions by others in an
already loaded older page need not appear immediately; refresh history on
reconnect and after the current user deletes a message. Reconcile pages and
live snapshots by message ID. Messages displaced from the newest page remain
available in loaded history without duplicates or silently presented gaps.

On reconnect, and whenever a replacement snapshot moves past the previously
loaded boundary, fetch missing history before joining it to the newer view.
Automatically backfill at most five pages per recovery. If that is insufficient,
keep the remaining older messages separate and offer the user a way to load
more; never present the separated sections as contiguous. Apply the same bound
to automatic history refresh, and keep any unrefreshed portion explicitly
separate until it is reconciled.

## 5. Posting and Deletion

Posting accepts only user-editable text. Reject empty or whitespace-only text
and text exceeding 4,096 UTF-8 bytes; the UI presents the same limit. The
backend derives the UID from the verified principal, resolves the current
public profile name and stores it with the message. An absent profile or name
uses `Name not set`; an unavailable profile read fails temporarily rather than
pretending the name is absent. The backend assigns the server timestamp and
canonical stored scope. Return the accepted message representation.

No idempotency contract is introduced. An uncertain network result may have
succeeded: the client must not automatically retry the post and must report
the uncertainty rather than silently creating a duplicate.

Deletion addresses a message by ID, checks the stored scope and enforces the
ownership and moderator rules. Return `204` on success. Use a consistent
not-found response for absent messages and messages outside the requested scope,
without revealing unauthorised messages.

Successful writes return after Firestore accepts them, without waiting for the
projection watch. The UI reconciles the accepted post or deletion with a
temporarily older snapshot and must not treat projection lag as a failed write
or restore a just-deleted message. Changes visible in the newest-page projection
produce live replacement snapshots.

## Account Message Cleanup

`POST /api/account/messages/cleanup` is a self-service account cleanup operation.
It requires a verified Firebase principal but does not require `canChat` or any
other chat permission. The target UID is always the authenticated principal UID;
the browser cannot supply or select another target UID.

The operation scans authoritative `messages` documents for the target UID and
anonymises each message as the administrator deletion worker does: set `uid` to
`__deleted_user__`, `name` to `Deleted User`, `text` to `{user deleted}`, retain
`deletedUserUid` as the target UID, and set `deletedAt` to a server timestamp.
The scan is not atomic across documents and must not claim success after a
partial scan or write failure. A retry is safe because already-anonymised
messages no longer match the target UID. Concurrent or later writes by the
account are outside the cleanup snapshot and may create more messages.

The successful response reports only the number of messages updated by that
attempt and returns `Cache-Control: no-store`. Empty and fully retried scans
return a successful zero count. Authentication uses the existing 401 response;
cleanup infrastructure failures use the stable `cleanup_failed` or
`cleanup_unavailable` error codes and never expose internal details.

## 6. Live Updates

The stream delivers one explicit chat scope and uses the existing authenticated
fetch-based SSE client. Every connection and reconnect receives a complete
replacement snapshot of the current newest page and an opaque synchronisation
cursor. Relevant changes produce further complete replacement snapshots;
intermediate states may be coalesced. The payload must not permit messages from
another scope to enter the view.

Reuse the shared SSE handler, authorisation invalidation, cursor and hub
machinery. Register before authorisation and snapshot acquisition. Commit the
projection and its global sequence atomically, read the page and cursor at one
consistent SQLite boundary, and hand over to later change notifications without
losing the final state. A malformed, unusable or stale stream cursor recovers
with a complete current snapshot rather than an incomplete replay. Reconnects
do not promise every intermediate change.

If the source watch fails, mark that scope unavailable, reset and close its
streams, and retry. Reads and new streams wait only within a bounded allowance
for a fresh validated baseline committed to SQLite; do not serve a known
disconnected projection as healthy. Network failure detection is not necessarily
immediate. Stream cancellation and shutdown unregister subscriptions and release
their per-connection resources. HTTP pages and SSE must not be cached by
browsers or intermediaries.

## 7. Projection Lifecycle and Capacity

Each HandPump instance maintains a disposable SQLite projection of at most the
newest 50 messages per admitted chat scope, plus the minimal metadata required
for synchronisation and pagination. A first-page request or stream admits a
scope on demand; concurrent requests share initialisation and one Firestore
query watch for that scope on that instance. Separate backend instances own
separate projections and watches. An empty chat is a valid view. Do not serve
an admitted view until its initial authoritative watch baseline is validated and
committed. Process restart, cache loss or watch recovery rebuilds a fresh view.

Keep an entry while it has an open stream. Otherwise it becomes eligible for
eviction two hours after the last relevant activity. Admission, an accepted new
stream, a newly observed message and the last stream disconnect establish or
renew the deadline; the watch's initial or recovery baseline is not itself a
new message. Ordinary reads and failed or unauthorised stream attempts do not
renew an existing entry. A new message may therefore retain a watched scope
even when nobody is currently viewing it. Stop observation and remove the
projection and admission data on eviction; messages posted after that are
discovered when the next request rebuilds the view.

Use the established on-demand projection lifecycle: share initialisation,
prevent callbacks from retired watches from changing replacement entries, and
make renewal and retirement races unambiguous. Eviction must not delete
authoritative messages or unrelated projections, reset the shared database
generation or sequence, or remove durable work. Extract and reuse common
admission, watch ownership and eviction machinery with Meet and voting
projections where it genuinely preserves their different policies; do not copy
another endpoint's lifecycle wholesale or force unlike policies into one.

Use compile-time limits of 20 admitted chat scopes and 100 concurrent chat
streams per HandPump instance. No new environment variables are required.
When admission reaches the scope limit, evict the least recently active entry
without an open stream. If every entry has an open stream, reject the new
admission with `503`; do not evict an active view. Reject excess stream
connections with `503`. Document retry behaviour and a stable error code in
OpenAPI; releases and failed initialisation must not leak capacity.

Emit structured operational logs when either capacity limit is approached or
causes a rejection, including the limit and current count without message
content, credentials or personal data. Avoid repeated warning storms while
keeping rejections observable. Existing known capacity limits should likewise
be appropriately logged when touched. Automatic alerts, alert infrastructure and
new environment configuration are outside this design.

## 8. Frontend Cutover

Replace ChatBox's Firestore subscription, creation and deletion with
authenticated API requests. Keep public scope type and ID explicit throughout
React state and API calls. Preserve chronological display, live arrivals,
own-message and moderator deletion, and access to older messages. The frontend
must not offer chat without `canChat`, accounting for inherited global
administrator permissions.

After all intended clients use the API, update Firestore rules so ordinary
frontend clients can no longer read, create, update or delete chat messages.
Retain only access required by separately owned account and admin flows until
they are migrated. Coordinate compatibility access with the frontend/backend
rollout; do not remove it prematurely.

## 9. OpenAPI and Verification

Document routes, scope parameters, page bounds and cursor behaviour, request and
response schemas, status and error codes, authorisation, capacity rejection,
uncertain post outcomes and SSE replacement payloads in OpenAPI before the
implementation is considered complete.

Verification should cover:

- Global (`global/main`) and Meet (`meet/<Meet ID>`) scopes, legacy `event`
  storage mapping, mandatory scope, missing or deleted Meets, and cross-scope
  cursors and message IDs.
- Newest-page selection, chronological ordering, timestamp ties, empty
  history, page boundaries and concurrent new messages.
- Authentication, inherited administrator permissions, `canChat`, own and
  moderator deletion, forbidden cross-user deletion, role revocation and
  separately authorised account export and deletion.
- Server-derived identity, profile fallback and read failure, timestamp and
  scope; blank and over-limit text; accepted writes, projection lag and
  uncertain post outcomes.
- Full stream snapshots, cursor boundaries, arrivals, deletions, coalescing,
  reconnect, invalid cursors, scope isolation, watch failure and recovery,
  cancellation cleanup and no-store headers.
- Older-page refresh, displaced messages, bounded backfill, visible gaps and
  reconciliation without duplicates or silently missing messages.
- Shared per-scope watches, two-hour idle expiry, active-stream retention,
  admission and retirement races, source baselines, scope and stream caps,
  capacity release and structured capacity logging.
- React API use and coordinated Firestore rules denial, while preserving
  explicitly retained account and admin operations.

The implementation includes Last Orders chat endpoints and scoped SSE streams,
bounded history and recovery reconciliation in React, and focused Go and React
coverage for the implemented behaviour.
