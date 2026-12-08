# Web Push Test Plan

Status: active
Updated: 2026-12-08

## Goals

Prove that web push preferences and browser endpoints use authenticated Last Orders APIs, while preserving notification delivery and existing email behaviour.

Core behaviours to prove:
- poll opened sends once per active endpoint
- poll completed sends once per active endpoint
- poll rescheduled sends exactly one additional notification when the dedupe key changes
- replay/reconnect does not duplicate identical keys
- disabling push prevents future sends
- users cannot manage other users' push endpoints
- global administrators can edit another user's preferences but cannot manage that user's browser endpoint
- concurrent per-Meet mute additions/removals compose
- sign-out cleans only the current browser before credentials are cleared and does not change the global preference
- endpoint and preference writes are rejected after deletion admission

## Frontend Unit Tests

Target files:
- `src/push/webPush.js`
- `src/hooks/useWebPushLifecycle.js`
- `src/hooks/useWebPushSettings.js`
- `src/components/pages/PreferencesForm.js`

### `src/push/webPush.test.js`
- reports unsupported status when browser APIs are unavailable
- enable flow requests permission and registers or refreshes the current endpoint through Last Orders
- endpoint API response contains only the stable endpoint ID, never subscription secrets
- enable flow sets `users/{uid}.webPushEnabled = true` through the private-profile API
- enable flow fails cleanly when feature flag is disabled
- enable flow fails cleanly when permission is denied
- disable flow deactivates only the current endpoint and unsubscribes the browser subscription
- disable flow sets `users/{uid}.webPushEnabled = false` through the private-profile API
- touch flow refreshes/reactivates the current endpoint through Last Orders
- VAPID rotation deactivates the old endpoint before registering the replacement
- sign-out coordinates pending endpoint requests, remains bounded during a stalled browser prompt/API, and does not disable other devices

### `src/hooks/useWebPushLifecycle.test.js`
- registers service worker on supported, feature-enabled browsers
- touches current endpoint on login/startup when uid exists
- does not attempt authenticated cleanup after credentials are gone
- ignores service worker messages with unrelated payloads
- emits foreground notification info on `push-received`

### `src/hooks/useWebPushSettings.test.js`
- enable sets local enabled state on success
- enable exposes user-facing error on failure
- disable clears local enabled state on success
- disable exposes user-facing error on failure

### `src/components/pages/Preferences.test.js` or `PreferencesForm.test.js`
- renders push controls when feature flag is enabled
- shows unsupported message when browser lacks required APIs
- shows permission status and busy state during enable/disable
- clicking enable/disable delegates to hook callbacks

## Service Worker Tests

Optional light-weight test approach without Playwright:
- unit test extracted notification-click helper logic if refactored
- manual browser verification for actual service worker push event handling

Manual service worker checks:
- push payload shows notification with expected title/body/tag
- click focuses existing app tab when already open on matching route
- click opens deep link when no tab is open

## Firestore Rules Tests

These tests cover the existing direct-client rules and legacy compatibility.
The runtime React push flow now uses Last Orders and does not rely on these
rules for endpoint registration or preference writes.

Target file:
- `firestore.rules`

Recommended harness:
- `@firebase/rules-unit-testing` with Firestore emulator

### `src/dbtools/push_endpoints.permissions.test.js`
- self create allowed at `users/{uid}/push_endpoints/{endpointId}`
- self update allowed
- self delete allowed
- cross-user create denied
- cross-user update denied
- cross-user delete denied
- self read allowed
- cross-user read denied
- notifier/admin read path allowed as designed
- existing `users` and `user-public` access patterns remain unchanged

## Last Orders API Tests

Target package: `last_orders/internal/lastorders/endpoints/accountdata`

- owner and global-admin preference access; unrelated callers are forbidden
- endpoint registration validates HTTPS URL, P-256 key and auth secret shape
- endpoint registration/refresh is idempotent and preserves creation time
- deactivation is idempotent, owner-only and leaves other devices/global preference unchanged
- private-profile responses never expose unknown nested endpoint credentials
- concurrent Meet mute additions and removals preserve unrelated Meet IDs
- endpoint and preference writes fail after deletion admission

## Manual End-to-End Checks

Use the local frontend, Firebase emulators and Last Orders backend.

### Scenario 1: Poll opened
- enable push for test user
- create/open poll
- verify one push notification arrives
- verify notifier action doc records push open key
- trigger listener replay/restart and verify no duplicate

### Scenario 2: Poll completed
- complete poll
- verify one push notification arrives
- verify action doc records current complete key
- replay listener and verify no duplicate

### Scenario 3: Poll rescheduled
- change selected venue or restaurant/time
- verify exactly one additional push notification arrives
- verify new complete key exists in action tracking

### Scenario 4: Disable push
- disable push in preferences
- trigger subsequent open/complete event
- verify no push arrives for disabled endpoint

## Acceptance Evidence

Collect evidence as:
- unit/integration test pass output
- screenshots of preferences enable/disable states
- screenshots or logs of delivered browser notifications
- API responses for registration/deactivation (never subscription secrets)
- Last Orders logs showing delivery/deactivation/failure counts
