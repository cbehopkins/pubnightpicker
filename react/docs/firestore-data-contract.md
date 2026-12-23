# Firestore Data Contract and Meet Data Flow

## Purpose
This document describes the effective Firestore data contract used by the app and the normal Meet lifecycle:
- create a poll
- add venues to a poll
- vote and attendance updates
- complete poll
- render a current Meet

The frontend uses Meet and Venue models while preserving the historical Firestore collection and field names.

## Canonical Schema Registry

The machine-readable source of truth for the current production schema is now in:

- ../../schema/firestore/contract-manifest.json
- ../../schema/firestore/collections/*.schema.json

Scope policy:

- The registry records the client-visible schemas defined by React and the
	legacy `firebase_sub` rules and implementation.
- Last Orders is the current Go backend. Its behaviour is defined by the Go
	listeners, services and tests; its exclusion from this registry means its
	backend-specific contracts are not fully catalogued here.
- Cellar and sweego_client are not Firestore contract owners.
- Shared exceptions: `config/diagnostics` and `config/admin_delete` are consumed by
  React and Last Orders only.

This document remains a human-readable companion and flow guide.

## Source of Truth in Code
Key implementation references:
- src/dbtools/polls.js
- src/dbtools/venues.js
- src/hooks/useMeets.js
- src/hooks/useVenues.js
- src/utils/meetSorting.js
- src/hooks/useVotes.js
- src/hooks/useAttendance.js
- src/components/pages/ActivePolls.js
- src/components/pages/CurrentMeets.js
- firestore.rules

## Collections and Document Shapes

### config/diagnostics

Global runtime configuration, readable and writable only by admins through the
client SDK. Only the explicitly documented `config` documents are granted access.

- `SilenceNotifications`: optional boolean; absent document/field means false.
- `NotifyPollActorWhenSilenced`: optional boolean, default false; allows live
	opening notifications to the human creator and initial completion notifications
	to the human completer, respecting personal notification preferences.
- `KeepChatNotificationsWhenSilenced`: optional boolean, default false; keeps
	normal global/event-chat push audiences live.
- Client deletion and unknown fields are denied.

The secondary settings are ignored when silence is off. Mailing-list and test
notifications have no live exception. Actors without eligible email/push targets
receive nothing; no alternative recipient is substituted. Existing actor-less
polls and rescheduling have no actor exception.

Diagnostics uses merge writes and a document subscription. Last Orders watches
the document and samples its value once per email or push attempt. An initial read
or validation failure defers submission; subsequent watch failures retain the
last known value and retry. Suppressed email and push notifications, including
test notifications, are handled without live delivery or later replay. Email
sandbox failures are logged and ignored. Push delivery skips the service call,
quota consumption and endpoint invalidation, and commits its existing accepted
state atomically with cell completion. Eligibility rules remain unchanged.

The switch persists until manually cleared. The Python backend is unaffected.
Already-selected live sends cannot be cancelled, and a GUI write
acknowledgement does not confirm observation by every backend instance. No new
Firestore index or document migration is required. Deploy rules and the updated
Last Orders backend before relying on the GUI control.

Poll documents optionally carry `createdByUid` and `completedByUid`. React writes
the authenticated UID atomically with creation/completion, respectively. Creator
identity is immutable; completion attribution can only be attached during human
completion and is removed on rescheduling or automatic completion. Rules retain
actor-less legacy compatibility. The audit trail is not an identity source for
notification policy. No backfill of old actors is performed.

### pubs collection
Document id: venue id (historical collection name retained).

Fields commonly used:
- name: string, required for display
- venueType: string enum, one of pub, restaurant, event
- web_site: string optional
- map: string optional
- address: string optional
- location_id: string optional, referencing a Location by its stable id
- notes: string optional
- pubImage: string optional
- parking: boolean optional
- food: boolean optional
- dog_friend: boolean optional
- beer_gerden: boolean optional
- banned: boolean optional

Compatibility rule:
- If venueType is missing, the frontend treats it as pub (see src/utils/venueModel.js).
- Location references are the sole location classification. Historical `out_of_town` values may remain in stored documents but are ignored.
- Legacy unassigned Venues may still have no `location_id`; a newly supplied reference must identify an active Location.

### catalogue_action_audit collection

Last Orders atomically records authenticated Venue and Location creation,
updates and deletion. Entries contain `at`, `actorUid`, `actionType`,
`resourceType`, `resourceId`, `resourceName` and `changedFields`. Clients access
the audit via the administrator-only API; caller-attributed entries also appear
in account exports. Existing changes are not backfilled and entries have no
automatic retention policy.

### locations collection
Document id: stable Location id.

Last Orders owns this collection; clients use the public Locations API rather
than writing these documents directly.

Fields:
- `name`: trimmed display name, required
- `map_url`: optional absolute map URL
- `deleted_on`: optional Firestore timestamp; presence marks a tombstone

The public list omits tombstones. Public lookup by Location id retains the
name, map URL and deletion status for historical Venue and Group references.
Names are unique after trimming and Unicode case folding, including names held
by tombstoned Locations; the normalized name `all` is reserved. Last Orders
maintains `location_name_keys/{sha256(normalized_name)}` reservations
transactionally with Location create and rename operations. Tombstoning keeps
the reservation, preventing a deleted name from being reused. The API exposes
`deleted_on` as `deleted_at` and omits that field for active Locations.

### polls collection
Document id: poll id.

Fields:
- date: string in YYYY-MM-DD
- completed: boolean
- pubs: map keyed by venue id
- selected: venue id when completed
- restaurant: venue id when applicable and selected for restaurant branch
- restaurant_time: optional string in HH:mm, meetup time chosen by completer when restaurant is associated
- previous_pubs: array of venue ids, used on reschedule

The frontend Meet adapter translates `completed` to `votingCompleted`, `pubs` to
`venues`, `selected` to `selectedVenueId`, and the remaining venue/restaurant
fields to their domain names. These are in-memory names only; reads and writes
continue to use the fields listed above.

polls.pubs map shape:
- polls/{pollId}.pubs.{venueId}.name: string
- polls/{pollId}.pubs.any: special global entry used by voting logic

### votes collection
Document id: poll id.

Shape:
- map of venue id to array of user ids
- includes any key for global votes

Examples:
- votes/{pollId}.{venueId}: array of uid
- votes/{pollId}.any: array of uid

### attendance collection
Document id: poll id.

Shape:
- map of venue id to attendance object

Examples:
- attendance/{pollId}.{venueId}.canCome: array of uid
- attendance/{pollId}.{venueId}.cannotCome: array of uid
- attendance/{pollId}.{venueId}.eta: map of uid → HH:MM string (optional)

Important:
- Restaurant attendance uses the same venue-id keyed model, not a separate schema.
- The `eta` field is optional; it is absent unless at least one user has set an ETA.
- An ETA is only meaningful when the user is in `canCome`. Setting `cannotCome` or clearing attendance automatically deletes the user's ETA key in the same write.
- ETA values are stored as `"HH:MM"` time-of-day strings (24-hour format). No date component is stored — the event date is on the poll document.

### roles collection
Document id: role name.

Shape:
- map where uid keys exist when user has role
- special handling for admin in app logic and rules

### users collection
Document id: auth uid. The document ID is the identity; no `uid` field is stored.
This private profile contains email and notification, arrival-time, and web-push
settings.

### user-public collection
Document id: auth uid. Public profile fields are `name`, `photoUrl`,
`customPhotoUrl`, and `votesVisible`. `customPhotoUrl` is the custom avatar URL
string, or an empty string when no custom avatar is selected.

pushPreferences map fields:
- pollOpens: boolean (default true when absent)
- pollCompletes: boolean (default true when absent)
- globalChat: boolean (default false when absent)
- eventChat: boolean (default false when absent)

Migration default: if `pushPreferences` is missing, treat as
`{ pollOpens: true, pollCompletes: true, globalChat: false, eventChat: false }`.

### messages collection
Document id: message id.

Chat message payload, read/write controlled by chat permissions.

Admins can also read/query messages for account deletion without `canChat`.
Without message-moderation permission, admin updates are restricted to the
account-deletion anonymization fields (`uid`, `name`, `text`, `deletedUserUid`,
`deletedAt`), with the standard deleted-user values, the original author's UID,
and a server timestamp. Message scope and creation time remain unchanged.
This does not grant admins chat-posting, general editing or message-deletion
permissions.

Fields:
- uid: string (author uid)
- name: string (author display name)
- text: string (message body)
- createdAt: timestamp
- scopeType: string, one of "global" or "event" (required on all new writes)
- scopeId: string ("main" for global chat; Meet document ID for the persisted "event" chat scope)

Lazy migration note: legacy messages written before the scoped fields feature may
lack `scopeType`/`scopeId`. The ChatBox component treats any message without
`scopeType=="event"` as belonging to global chat.

### open_actions and comp_actions collections
Support collections used in poll lifecycle workflows and cleanup.

### config/admin_delete

Admin-only runtime kill switch for the Last Orders Admin Delete Service:

- `paused`: boolean; `true` prevents new deletion work from being dispatched.
- Opening Diagnostics transactionally creates `paused: false` if the document or
  field is missing, without overwriting an existing value or other fields.
- The "Pause admin deletions" checkbox follows confirmed Firestore updates and
  merge-writes only `paused`. Read, initialization and write failures are displayed.
- Admins may read and create the document and update `paused` while preserving
  existing metadata. Existing validation for optional `reason`, `pausedAt`,
  `updatedByUid` and `updatedAt` metadata writes is retained.
  Non-admin access, malformed values, unknown field writes and deletion are denied.

Paused requests remain pending and become eligible again when resumed.
Already-dispatched work is not cancelled. Deploy the updated Firestore rules
before using the control. The incorrect `system_config/admin_delete` rule has
been removed; this control uses only `config/admin_delete`.

### notification_req and notification_ack collections
These collections remain part of the legacy notification workflow. React no
longer reads or writes them for push diagnostics; the current diagnostics UI
uses the authenticated Last Orders API. Existing Firestore rules and legacy
notification workflows are unchanged.

Document id: application-defined notification correlation key.

Shape:
- arbitrary event key to request value in notification_req
- matching event key to mirrored request value in notification_ack

The request/ack values are notification-tool correlation mirrors. They are not
used by the React push diagnostic and do not indicate that a browser displayed
a notification.

### chat_push_actions collection
Document id: message id (same id as the corresponding `messages` doc).

Written exclusively by the Python notifier via admin SDK. No client read/write access.

Fields:
- scopeType: string ("global" or "event")
- scopeId: string ("main" for global, pollId for event)
- notified: array of uid strings (users who have already received a push for this message)
- createdAt: timestamp

Purpose: per-message dedup for chat push notifications. The notifier checks this
doc before sending to avoid re-notifying users across retries or trigger replays.

## Normal Event Data Flow

### Lifecycle Diagram
```mermaid
sequenceDiagram
	autonumber
	actor U as User
	participant UI as React UI
	participant P as polls/{pollId}
	participant V as votes/{pollId}
	participant A as attendance/{pollId}
	participant PUB as pubs/{venueId}

	U->>UI: Create Poll(date)
	UI->>P: set {date, completed:false}
	UI->>V: set {any: []}
	UI->>A: set {}

	U->>UI: Add venue to poll
	UI->>PUB: read venue name
	UI->>P: update pubs.{venueId}.name

	U->>UI: Vote / clear vote
	UI->>V: arrayUnion/arrayRemove uid on {venueId} or any

	U->>UI: Set attendance
	UI->>A: update {venueId}.canCome / cannotCome

	U->>UI: Complete poll (selected venue)
	alt No restaurant candidates on poll
		UI->>P: update {completed:true, selected}
	else One restaurant candidate
		UI->>P: update {completed:true, selected, restaurant:restaurantId, restaurant_time:meetupTime}
	else Multiple restaurant candidates
		UI->>UI: Prompt user to choose restaurant and meetup time
		UI->>P: update {completed:true, selected, restaurant:chosenRestaurantId, restaurant_time:meetupTime}
	end

	UI->>P: subscribe completed future events
	UI->>PUB: read selected venue (+ optional restaurant venue)
	UI->>V: read votes for selected/restaurant + any
	UI->>A: read attendance for selected/restaurant
	UI->>U: Render Current Meet (venue + optional restaurant section)
```

### 1. Create Poll
User action:
- create a poll date

Writes:
- polls/{pollId} with date and completed false
- votes/{pollId} initialized with any
- attendance/{pollId} initialized empty

### 2. Add Venue To Poll
User action:
- add selected venue to active poll

Write:
- polls/{pollId}.pubs.{venueId}.name set from venue data

### 3. Voting
User action:
- vote up or cancel vote for venue

Writes:
- votes/{pollId}.{venueId} array union/remove uid
- votes/{pollId}.any can also be used

### 4. Attendance
User action:
- can come, cannot come, clear attendance

Writes:
- attendance/{pollId}.{venueId}.canCome and cannotCome arrays updated atomically

### 5. Complete Poll
User action:
- complete poll with selected venue
- optional restaurant choice logic if multiple restaurants on poll

Writes:
- polls/{pollId}.completed true
- polls/{pollId}.selected set
- polls/{pollId}.restaurant set only when applicable
- polls/{pollId}.restaurant_time set only when restaurant is applicable

### 6. Current Meet Rendering
Reads:
- future completed polls
- selected venue from polls
- optional restaurant venue from polls.restaurant
- votes and attendance docs by poll id

UI behavior:
- show selected venue details
- show restaurant section only when restaurant field is present and venue exists
- maintain separate attendance controls for main venue and restaurant

## Data Invariants
- A completed poll must have completed true and selected set.
- restaurant field is optional and should only exist when chosen or derived by completion logic.
- restaurant_time is optional and should only exist when restaurant exists on the same poll doc.
- Missing venueType means pub for compatibility.
- Attendance and votes are keyed by venue id within poll-scoped docs.
- Poll deletion should clean up related poll-scoped docs (polls, votes, attendance, open_actions).
- For notification request/ack records, cleanup can be deferred and run as a post-event tidy-up task.

## Access and Permissions Summary
See full rules in firestore.rules.

At a high level:
- pubs: public read, managed write permission
- polls: public read, controlled update/create/delete permissions
- votes and attendance: authenticated read/update, controlled create/delete
- roles and users: restricted by auth and role checks
- notification_req and notification_ack: legacy notification workflow; rules retain admin access and the notification tool uses Admin SDK

## Legacy Collection Names

The Firestore collections remain named `polls` and `pubs`, and the poll fields
remain `completed`, `pubs`, `selected` and their existing variants. These are
storage contracts, not the frontend domain model. No Firestore rename or data
migration is part of the Meet and Venue terminology refactor.
