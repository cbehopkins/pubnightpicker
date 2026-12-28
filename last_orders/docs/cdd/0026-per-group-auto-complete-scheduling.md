# CDD: Per-Group Poll Auto-Completion Scheduling

**Status:** ready-for-design
**Date:** 2026-12-28
**Related:** [Poll Auto-Completion](0004-auto-complete.md); [Event Recurrence](0005-event-recurrence.md); [Durable Timers](../../docs/adr/0014-durable-timers.md); [Group Membership and Configuration](../adr/0011-group-membership.md); [Controllable Application Time](0020-controllable-application-time.md)
**GitHub:** cbehopkins/pubnightpicker#213

## 1. Purpose

Allow each Group to configure when poll auto-completion runs. The scheduling
system must reuse durable Cellar timers and the existing poll auto-completion
workflow, while replacing the current single global 16:00 Europe/London timer
with per-Group schedules.

This CDD defines the schedule domain model, group settings contract, timer
lifecycle and auto-completion discovery scope. It does not add auto-create,
mailing-list or other future scheduled actions.

## 2. Scope

### In scope

- A typed, optional auto-completion schedule in Group settings.
- The schedule editor in the existing Group Properties UI.
- Validation and merge-patch semantics for schedule changes and removal.
- Reusable calendar recurrence support in Cellar.
- One durable timer identity per scheduled Group.
- Runtime reconciliation when a persisted schedule is added, changed or removed.
- Per-Group poll discovery and Truth identity.
- Catch-up and startup recovery for missed scheduled occurrences.
- Failure behaviour that preserves future normal scheduling.

### Out of scope

- Automatic Meet creation.
- Mailing-list, newsletter or arbitrary per-Group scheduled events.
- One-off schedules.
- Automatic migration of existing schedules.
- Immediate execution when a schedule is first added or edited.
- A generic job registry or arbitrary JSON schedule configuration.

## 3. Terminology

A **schedule** is a recurrence rule together with a wall-clock time and IANA
timezone. It defines when auto-completion discovery may run for one Group.

A **due occurrence** is the latest scheduled wall-clock time strictly at or
before application time. A schedule may have different due occurrences for
different Group timezones.

A **timer callback** is the mechanism that observes a due occurrence. It must
not complete polls itself. Discovery remains responsible for finding eligible
open polls and constructing per-poll Truths.

## 4. Schedule representation

The schedule is stored as a typed optional property named
`automatic_meet_completion_schedule` in `PATCH /api/groups/{group_id}/settings`.
The existing settings merge-patch convention applies:

- An omitted property leaves the persisted schedule unchanged.
- A JSON `null` removes the schedule and disables auto-completion for the Group.
- An invalid object is rejected with `400 invalid_settings`.
- Omitted schedule properties in existing records remain optional at the API
  boundary until the feature has a stored schedule.

The illustrative shape is:

```json
{
  "automatic_meet_completion_schedule": {
    "frequency": "weekly",
    "interval": 1,
    "weekdays": [2],
    "time": "16:00",
    "timezone": "Europe/London"
  }
}
```

The schedule fields are:

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `frequency` | string | yes | `daily`, `weekly`, `monthly` or `yearly` |
| `interval` | integer | no | Recurrence interval; defaults to 1 and must be at least 1 |
| `time` | string | yes | 24-hour `HH:MM` wall-clock time |
| `timezone` | string | yes | Valid IANA timezone name; `UTC` is valid |
| `weekdays` | integer array | weekly | Weekday numbers, with Monday = 0 and Sunday = 6 |
| `month_day` | integer | monthly/yearly | Day of month, from 1 to 31 |
| `weekday` | integer | monthly/yearly alternative | Monday = 0 through Sunday = 6 |
| `nth` | integer | with `weekday` | 1 through 5 or -1 for the final matching weekday |
| `month` | integer | yearly | Month number, from 1 through 12 |

Rules:

- `daily` requires `time` and `timezone`; it does not require weekday or month
  fields.
- `weekly` requires one or more `weekdays`.
- `monthly` requires either `month_day` or `weekday` plus `nth`.
- `yearly` requires `month`; it also requires either `month_day` or `weekday`
  plus `nth`.
- Invalid combinations are rejected rather than silently ignored.
- Unknown fields are rejected.
- One-off schedules are not represented.
- There is no separate `start_date` field. A schedule's persisted configuration
  supplies its recurrence anchor from the effective configuration date. This
  anchor is not changed merely because a different time-of-day is edited;
  changing the recurrence shape or frequency creates a new schedule lifecycle.

The existing event recurrence contract remains the vocabulary for weekly,
monthly and yearly rules. Invalid calendar dates do not shift to another date:
for example, April 31 and February 29 in a non-leap year have no occurrence.
A valid fixed-month-day schedule skips such a month or year. Ordinal rules may
select the final matching weekday with `nth = -1`.

## 5. UI contract

The existing Group Properties page remains the editing surface. Group
administrators and inherited global administrators may add, edit or remove the
`automatic_meet_completion_schedule` property.

The UI must provide:

- The existing Group selector.
- A schedule enabled/disabled control.
- Frequency selection.
- A time control.
- A timezone control or timezone selector.
- Weekly weekday selection where applicable.
- Monthly fixed-date or ordinal-weekday selection where applicable.
- Yearly month and fixed-date or ordinal-weekday selection where applicable.
- Interval input where applicable.
- Save and discard behaviour consistent with the existing page.

Choosing removal in the UI sends `null`. Saving a schedule does not invoke
auto-completion. It only reconciles the future timer configuration.

## 6. Timezone and daylight-saving behaviour

The schedule's IANA timezone is authoritative. Recurrence evaluation and due
occurrences use that timezone, not a server timezone and not the Meet date
boundary timezone.

The implementation must reuse the same `time.Date` and IANA location semantics
as existing `TimerDailyCalendar` behaviour:

- Preserving wall-clock time across DST transitions.
- If a wall-clock time is nonexistent during a spring-forward transition,
  Go's location behaviour determines the shifted valid occurrence; it must not
  loop or invent a local date.
- If a wall-clock time is ambiguous during a fall-back transition, use the
  earlier local occurrence, matching current Cellar calendar behaviour.

The schedule calculator must be deterministic: the same schedule, anchor and
application time produce the same due occurrence.

## 7. Cellar calendar timer extension

The reusable Cellar timer API must gain calendar recurrence modes needed by this
feature. It must accept the schedule shape above and calculate the next deadline
in the configured timezone.

The existing fixed-delay, fixed-rate and daily calendar modes remain unchanged.
The implementation may add a general calendar recurrence mode or typed calendar
recurrence variants. It must not weaken the existing durable-timer lifecycle
contract or the callback, lease and producer-lock rules.

A callback must receive an immutable application-owned occurrence containing:

- Stable timer name.
- Group ID.
- Observed occurrence date or time.
- Schedule timezone.

A callback must not carry mutable schedule configuration in Truth evidence.

## 8. Per-Group timer lifecycle

The timer name for a Group is derived solely from the opaque Group ID:

```text
autocomplete.group.{group_id}
```

Each schedule has at most one durable Cellar timer. Timer identity is separate
from timer callback configuration. Registering or scheduling the same name
after restart must converge on the persisted timer rather than create a second
identity.

On startup:

1. Load the current schedule for every existing scheduled Group.
2. Register and reconcile that Group's timer.
3. Compute the latest due occurrence for the schedule.
4. Recover missed discovery only through the normal startup recovery path after
   required projections are ready.

Startup must not trigger a run for a schedule merely because it was saved later
than the latest due time. It may recover a legitimately missed run whose timer
was due while the backend was unavailable.

For a settings change:

- If a valid schedule is added or changed, reconcile the timer to the next
  matching occurrence strictly in the future.
- Updating a schedule must not execute auto-completion as a side effect.
- Removing a schedule must disable and delete or permanently disarm its timer.
- A callback already claimed and admitted before the reconciliation must be
  allowed to finish; it may observe the schedule that created it.
- Future callbacks must use the reconciled schedule.

The settings patch and timer reconciliation must be convergent. Reconciliation
may happen from either the settings change path or a settings listener/watch;
it must not depend on exactly-once HTTP side effects. Restart or re-observation
must produce the same timer state.

Settings writes must not be assumed to synchronise timer state inside the HTTP
handler. The runtime must observe persisted settings changes through a
Firestore listener or equivalent reconciliation mechanism.

## 9. Existing Group migration

At rollout there is currently one existing Group. There is no automated upgrade
requirement for that Group.

The operator may manually set `automatic_meet_completion_schedule` to the
existing global default:

```json
{
  "frequency": "daily",
  "interval": 1,
  "time": "16:00",
  "timezone": "Europe/London"
}
```

No database upgrade or migration is required. A Group with no persisted schedule
has auto-completion disabled unless the operator deliberately seeds it.

This manual seed replaces, rather than supplements, the current global timer.
After rollout, the application must not retain or schedule an additional
global auto-completion timer.

## 10. Truth and discovery scope

The existing `DailyPollAutoCompleteDue` Truth is replaced or generalised by a
per-Group scheduled-Discovery Truth. The resulting evidence must include:

- Group ID.
- Observed occurrence date or time.
- Schedule identity or timezone sufficient to reproduce the expected result.

A Truth identity must distinguish the Group and occurrence. It must not use a
global date alone. The existing idempotency and replay model remains in effect.
A duplicate delivery for the same Group and occurrence is coalesced.

Discovery must query open polls whose persistent `groupId` equals the Truth's
Group ID and whose date is within:

```text
completed == false
poll.groupId == scheduled Group ID
date >= PollsSince
date <= ObservedOn in the schedule timezone
```

Discovery must not process polls from another Group. It must construct one
`PollAutoCompletionDue` Truth per matching poll, including the Group ID and
poll date in the evidence and identity where necessary.

One callback/catch-up invocation may process multiple overdue calendar days, but
it creates discovery work for the latest due occurrence once rather than replaying
one Truth per missed occurrence. The existing `PollsSince` floor remains
authoritative and no per-schedule historical cutoff is introduced.

The first run for a newly configured Group may consider older open polls in that
Group because discovery is eligible-poll based and has no schedule creation
date cutoff, subject to `PollsSince`. However, a settings save itself does not
trigger that run.

## 11. Catch-up and startup recovery

When the backend is unavailable across one or more scheduled occurrences, the
next run uses the latest due occurrence in the Group's timezone and performs
one catch-up discovery through that occurrence.

It does not replay every missed occurrence. Discovery's date-bound query can
cover multiple missed calendar dates in one invocation.

Startup recovery remains after required projections are ready. It must use the
same calendar calculation as the scheduled timer callback. A startup and a timer
callback must converge on the same Group-and-occurrence Truth identity.

## 12. Failure behaviour

A discovery, candidate or close failure follows the existing replayable Cellar
and idempotency rules. A callback-level failure must not delete or permanently
disable the Group timer.

A failed run is logged and completes without replacing the timer. The schedule
remains persisted and the next normal occurrence becomes due normally. The
implementation must not add an immediate or shortened retry solely for a failed
scheduled run.

Normal per-poll completion, ambiguous-poll handling and manual-completion races
remain as specified in CDD-0004.

## 13. Rescheduling and race guarantees

Cellar rescheduling must be race-safe across multiple backend instances:

- The scheduler may claim at most one timer occurrence through the existing
  Cellar lease mechanism.
- A settings reconciliation for an existing Group must replace the future
  deadline atomically or converge safely through an external settings watcher.
- A stale reconciliation must not undo a newer schedule edit.
- A stale callback result must not re-arm a timer using an old schedule after
  a newer schedule or removal has been persisted.

The implementation must ensure that removal wins for future work. In-flight
callback work may finish, but no callback admitted from the removed schedule
may create a future occurrence for that timer.

## 14. Concurrency and idempotency

Truth identities remain based on application-owned evidence, not Firestore
document snapshots. Candidate and Close handlers re-read current poll, vote and
venue state before mutation.

The per-Group Truth and every downstream Truth may be replayed safely.
Duplicate discovery of the same Group and occurrence may not create duplicate
completion work. The Close handler continues to use the conditional
`completed == false` transition from CDD-0004, so manual completion remains the
first committed selection for an already-completed poll.

## 15. Validation and test requirements

Implementation and tests must cover:

- Every supported frequency and interval shape.
- Unknown and invalid schedule fields.
- Removing a schedule with JSON `null`.
- Merge-patch preservation of unrelated settings.
- Group administrator and global administrator update authority.
- Daily, weekly, monthly and yearly next-occurrence calculation.
- Monday = 0 weekday numbering.
- Monthly fixed dates, ordinal weekdays and the final weekday.
- Skipping invalid month and February 29 dates.
- Year intervals and interval anchors.
- DST forward and backward transitions.
- UTC and Europe/London schedules.
- Schedule save with no immediate callback or poll mutation.
- Schedule edit changing a future deadline.
- Schedule removal preventing future work.
- Multiple backend instances claiming only once.
- Stale reconciliation cannot restore a removed or older schedule.
- Startup registration and missed-run catch-up.
- Duplicate callback delivery and Truth replay.
- Discovery filtering by Group ID and `PollsSince`.
- Discovery only processing open polls through the latest occurrence.
- Callback failure preserving the next normal schedule.
- Existing CDD-0004 winner, ambiguous, conditional close and manual-race tests.

## 16. Acceptance criteria

- The Group settings API accepts and returns the typed schedule field.
- JSON `null` removes the schedule and leaves no future timer for the Group.
- The Group Properties UI can add, edit and remove the schedule.
- Saving a schedule never immediately completes or discovers polls.
- The next matching occurrence is calculated strictly after the edit time.
- Cellar can schedule daily, weekly, monthly and yearly local wall-clock
  occurrences in an IANA timezone.
- One timer exists for each configured Group and no global auto-completion timer
  remains after the rollout seed.
- Settings edits and removals take effect through runtime reconciliation and
  survive backend restart.
- Duplicate and replayed work converges on the same per-Group truth and poll
  completion result.
- Discovery and completion remain Group-scoped.
- Missed runs catch up once through the latest due occurrence, rather than
  replaying every missed occurrence.
- Schedule callback failures do not permanently delete or disarm the timer.

## 17. Rollout and verification

There is no database upgrade or migration for schedules. At rollout, a
maintainer may manually add the sole existing Group's schedule through
`PATCH /api/groups/{group_id}/settings`:

```json
{
  "automatic_meet_completion_schedule": {
    "frequency": "daily",
    "interval": 1,
    "time": "16:00",
    "timezone": "Europe/London"
  }
}
```

A manual seed replaces the former global timer. Groups without this persisted
field remain disabled. Removing the field or setting it to JSON `null` disables
future discovery for that Group and must not complete a poll in the patch
request itself.

Verification uses only emulator or local test environments: confirm the
settings response contains the typed schedule, edit and removal reconcile the
correct `autocomplete.group.{group_id}` timer, discovery contains the Group ID,
and poll queries exclude other Groups and dates outside `PollsSince` through the
latest schedule occurrence. Restart the backend and verify startup converges on
the same timer and Truth identity, while no immediate completion or discovery
is caused by an HTTP settings edit.
