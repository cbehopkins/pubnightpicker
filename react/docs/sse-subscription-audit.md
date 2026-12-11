# Frontend SSE subscription audit

This audit records the current frontend and candidates for discussion, not
approved behavioural changes. Connections are per browser tab unless noted.
The local split-port workaround does not reduce their number. Production HTTP/2
avoids the HTTP/1.1 per-origin connection budget when negotiated, but still has
finite stream and server resource limits.

## Inventory

| Stream | Current lifetime and consumers | Freshness assessment and possible change |
| --- | --- | --- |
| Permissions | [App](../src/App.js) starts [useRoles](../src/hooks/useRoles.js) for the signed-in user and closes it on sign-out or unmount. It controls routes and privileged actions application-wide. | Keep live for now: a reset or failure clears permissions and disables privileged controls. Any alternative must preserve that fail-closed behaviour; the server remains the authorisation authority. |
| Public profiles | No application-wide profile stream. Voting and attendance snapshots provide participant summaries, while chat and explicit profile displays use individual profile reads. | Profiles are one-off reads with cache invalidation, so deleted or changed profiles are not retained indefinitely. Vote visibility and anonymity continue to come from the vote and attendance snapshots. |
| Venues | [useVenues](../src/hooks/useVenues.js) shares one native EventSource among subscribers for the Venue list and management views. Active Polls and Current Meets use paginated ordinary API reads instead. | Keep live Venue updates for the list and unrelated consumers. Poll and Meet pages refresh Venue data on entry and expose loading, retry and stale-data states. |
| Open Meets | [useOpenMeets](../src/hooks/useMeets.js) remains live for [Active Polls](../src/components/pages/ActivePolls.js). Diagnostics candidate lists use refreshable one-off API reads. | Closing and reopening diagnostics retrieves current data; manual refresh updates the Meet list and candidate previews while stale responses are ignored. |
| Current Meets | [useCurrentMeets](../src/hooks/useMeets.js) shares a stream per Group and user while [Current Meets](../src/components/pages/CurrentMeets.js) is mounted. | Keep live provisionally for changes to upcoming Meet details. The current snapshot includes a selected Venue summary, which may reduce the need for the separate full Venue stream in some display paths. |
| Votes | [useVotes](../src/hooks/useVotes.js) shares one stream per Group and user across subscribed Meets, reconnecting as the set of Meet IDs changes. Active Polls subscribes for signed-in users; Current Meets does so only when voter lists are permitted. It closes after the last listener leaves. | Keep live provisionally on the relevant view. Preserve own selections, pending writes, voter visibility, permissions and snapshot/stream race handling. Investigate whether any specific view needs only a one-off snapshot. |
| Attendance | [useAttendance](../src/hooks/useAttendance.js) likewise shares one stream per Group and user across subscribed Meets and closes it when no Meets remain. Active Polls and Current Meets subscribe for signed-in users. | Keep live provisionally on the relevant view. Preserve attendance controls, ETA, participant summaries, mutation reconciliation and visibility on reconnect. |
| Chat | Each [ChatBox](../src/components/chat/ChatBox.js) opens a stream when chat is permitted and the scope is valid, and closes it on unmount or scope change. It appears on the chat page and in an opened Meet chat modal. Separate mounted boxes can make separate connections. | Live updates are appropriate while a conversation is open. Retain history reconciliation, deletions, cursor recovery and permission resets. Check whether duplicate boxes for the same scope can actually coexist before considering sharing. |
| Meet action audit | The [admin logs panel](../src/components/pages/DiagnosticsPage.js) opens one stream while mounted, reconnecting when its selected time window changes. | Consider a snapshot and explicit refresh for this infrequently used administrative view, if delayed audit visibility is acceptable. Check existing API support before choosing a replacement. |
| Diagnostics configuration | The notification and administrator-deletion panels share one live configuration subscription while mounted. | The shared stream retains cross-administrator updates and closes after the last consumer leaves. Notification pending-write confirmation and deletion safeguards remain live-state driven. |

## Representative connection budgets

- A signed-in Active Polls page with at least one Poll can hold permissions,
  Open Meets, votes and attendance. It does not open the public-profile or
  Venue streams. Without Polls, the vote and attendance streams need not be open.
- Current Meets can hold permissions, Current Meets, attendance and, when
  voter lists are enabled, votes. It loads Venue data by API rather than opening
  the Venue stream. Opening a Meet chat can add another stream.
- The admin configuration page holds permissions and one shared diagnostics
  configuration stream. It does not open public-profile or diagnostics Open
  Meets streams; candidate lists use on-demand API reads.

These are code-derived examples, not measured maxima. Other mounted components,
permissions, loading states, tabs and reconnects can change the count. The
fetch-based helper uses `openWhenHidden: true`; background tabs can therefore
continue consuming connections. Native EventSource behaviour and browser
network limits also need consideration.

## Suggested investigation order

1. Establish per-page and per-action freshness requirements, including how
   long stale data may be shown and what happens on navigation, focus, errors,
   writes and reconnection. Measure actual concurrent connections for common
   journeys and both authenticated and anonymous users.
2. Verify individual profile reads and embedded summaries continue to satisfy
   participant-name, privacy and fallback requirements after profile changes
   or account removal.
3. Monitor API-loaded Venue pages for pagination, deletion, concurrent-edit and
   refresh behaviour, without assuming stale API reads are live.
4. Retain the live Meet audit stream and one shared diagnostics configuration
   stream; reassess alternative transports only when a separate requirement is agreed.
5. Re-measure, including background tabs and chat, before setting a durable
   connection budget. Keep domain streams independent; do not introduce a
   combined transport merely to reduce their count.
