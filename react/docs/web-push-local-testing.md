# Web Push Local Testing

## Frontend env (`react/.env`)
Create with `npx web-push generate-vapid-keys`

Set these values for local testing:

- `VITE_ENABLE_WEB_PUSH="true"`
- `VITE_WEB_PUSH_PUBLIC_KEY="<your-vapid-public-key>"`
- `VITE_USE_FIREBASE_EMULATORS="true"` (recommended for local rules/data testing)

Optional:

- `VITE_APP_VERSION="local-dev"`

## Last Orders push environment

Set these values before starting Last Orders:

- `ENABLE_WEB_PUSH=true`
- `WEB_PUSH_VAPID_PRIVATE_KEY=<your-vapid-private-key>`
- `WEB_PUSH_VAPID_SUBJECT=mailto:<contact-email>`
- `PUBNIGHTPICKER_WEB_BASE_URL=http://localhost:3000` (or the deployed frontend URL)

Configure Firebase Auth/Firestore emulators and the exact allowed frontend origin
as described in the [Last Orders README](../../last_orders/README.md) and
[authenticated API guide](../../last_orders/docs/authenticated-api.md). Push
delivery is part of Last Orders; the legacy `firebase_sub` notifier is not used
for this flow.

## Start commands

### React

From `react/`:

```bash
npm run dev
```

### Last Orders API

From `last_orders/`, start the API using the local emulator configuration
documented in its README. Keep the push feature flag and VAPID values out of the
frontend environment except for the public VAPID key.

## Verify lifecycle quickly

1. Open Preferences and click Enable Push.
2. In the browser Network panel, confirm the authenticated `PUT /api/users/{uid}/push-endpoints` succeeds and returns only `endpoint_id`. Do not export or share a HAR containing subscription keys.
3. Trigger a poll-open event and confirm a browser notification arrives once.
4. Complete a poll and confirm a completion notification arrives once.
5. Reschedule (change selected venue or restaurant/time) and confirm one additional notification.
6. Disable Push in Preferences and confirm the endpoint `DELETE` and preference update succeed, then verify no future push is sent.
7. Sign out normally and confirm this browser's endpoint is deactivated before the Firebase session is cleared; the global preference must remain enabled for other devices.
8. Make the API unavailable during logout and confirm the UI offers retry or sign-out anyway with a warning that notifications may continue on this browser.
9. After deletion removes a private profile, confirm any late endpoint is ineligible for delivery and is removed by the weekly HandPump sweep.

## Endpoint cleanup behaviour

The notifier automatically deactivates bad or stale endpoint docs to avoid repeated failed notifications:

- Missing subscription keys (`p256dh` or `auth`): endpoint is immediately marked inactive.
- Stale subscriptions (`404`/`410` from push service): endpoint is marked inactive.
- Non-retryable auth/permission failures (`400`/`401`/`403`): endpoint is marked inactive.

Retryable delivery failures still surface as retryable errors and are not auto-disabled.

## Test commands

### Frontend push tests

From `react/`:

```bash
npm run test:unit -- src/push/webPush.test.js src/hooks/useWebPushSettings.test.js src/hooks/useWebPushLifecycle.test.js src/components/pages/MainNavigation.test.js
npm run typecheck
```

### Last Orders API tests

From `last_orders/`:

```bash
go test ./internal/lastorders/endpoints/accountdata
```

The accountdata Firestore-emulator test covers concurrent mute updates,
registration refresh, multiple devices, idempotent deactivation, secret
projection and deletion-guard rejection. Run it with the dedicated demo
Firestore emulator as described in the repository guidance.
