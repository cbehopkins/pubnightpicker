# Frontend SSE subscription audit

This audit describes the frontend subscription inventory after the SSE lifetime refactor.
Connections are per browser tab unless noted. The local split-port development workaround
is separate from subscription lifetime.

## Inventory

| Stream | Current lifetime and consumers | Freshness and privacy behaviour |
| --- | --- | --- |
| Permissions | `useRoles` stays live for the signed-in user and closes on sign-out or unmount. It controls routes and privileged actions application-wide. | Keep live. Reset or failure clears permissions and disables privileged controls. The server remains the authorisation authority. |
| Public profiles | There is no application-wide public-profile stream. Chat and diagnostics fetch one public profile at a time through the Last Orders API and do not cache profile data across authentication transitions or chat reconnections. | Refresh profiles when chat snapshots or reconnect/reset events arrive. Missing, changed or deleted profiles must not retain or expose stale names or photos. The chat API and embedded summaries remain the privacy authority. |
| Venues | `useVenues` shares one native EventSource among subscribers and closes it when the last leaves. Venue management/editing and Venue statistics keep their live Venue source. | Active Polls and Current Meets load Venue details by API request instead of opening a Venue stream for that page. Preserve live updates in unrelated consumers and refresh after writes. |
| Open Meets | `useOpenMeets` remains live while Active Polls is subscribed. Diagnostics uses one-off API reads for its candidate list. | Keep live for Active Polls. Opening or refreshing diagnostics loads current data; stale responses must not overwrite a newer refresh or a closed panel. |
| Current Meets | `useCurrentMeets` stays live while Current Meets is mounted. | Keep live for changes to upcoming Meet details and the selected Venue summary. |
| Votes | `useVotes` stays live per signed-in user across subscribed Meet IDs and closes after the last listener leaves. Active Polls subscribes; Current Meets subscribes when voter lists are permitted. | Preserve own selections, pending writes, voter visibility, permissions and snapshot/stream race handling. |
| Attendance | `useAttendance` stays live per signed-in user across subscribed Meet IDs and closes after the last listener leaves. Active Polls and Current Meets subscribe. | Preserve controls, ETA, participant summaries, mutation reconciliation and reconnect visibility. |
| Chat | Each permitted ChatBox opens a stream for its valid scope and closes it on unmount or scope change. | Live updates remain appropriate while a conversation is open. Preserve history reconciliation, deletions, cursor recovery and permission resets. |
| Meet action audit | The Diagnostics admin logs panel keeps one live audit stream while mounted and reconnecting as its selected time window changes. | Keep live; no snapshot replacement changes this behaviour. |
| Diagnostics configuration | The notification and administrator-deletion panels share one live diagnostics configuration stream. | Keep one stream for the page. Preserve cross-administrator updates, write confirmation, authorisation and safe deletion controls, and stop at the last consumer. |

## Representative connection budgets

- A signed-in Active Polls page can hold permissions, Open Meets, votes and attendance, plus the independent Chat stream if a chat is open.
- Current Meets can hold permissions, Current Meets, attendance and, when voter lists are enabled, votes. A Meet chat can add one chat stream.
- The Diagnostics configuration page holds permissions and one shared diagnostics configuration stream. Autopopulate candidate reads are on-demand and the audit log is one live stream.

These are code-derived examples, not measured maxima. Tabs, reconnects and mounted components
can change the count. The EventSource-style streams remain independent domain streams; this
refactor does not introduce a combined transport.
