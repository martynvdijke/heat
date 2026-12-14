# Android push notifications (FCM)

The Flutter app in `mobile/` can receive HEAT alerts through Firebase Cloud
Messaging (FCM). This is the operator guide: creating the Firebase project,
configuring the server from the admin UI and checking delivery.

Architecture: the server owns the FCM service account and sends through the
FCM HTTP v1 API. The app ships **without** `google-services.json` and without
the Google Services Gradle plugin: after login it asks the server for the
Firebase client options (`GET /api/push/config`) and starts Firebase itself.
One Firebase project therefore serves every self-hosted HEAT instance that
points at it.

## 1. Create the Firebase project

1. Open the [Firebase console](https://console.firebase.google.com/) and create
   (or reuse) a project.
2. Add an **Android app** with the package name `xyz.vandijke.heat`. It must
   match `applicationId` in `mobile/android/app/build.gradle.kts`; a mismatch
   makes FCM reject token registration with `INVALID_ARGUMENT`.
3. Open **Project settings → General** and note the four values the app needs:
   - Project ID
   - App ID (looks like `1:1234567890:android:abcdef`)
   - API key (looks like `AIza...`)
   - Messaging sender ID
4. Open **Project settings → Service accounts**, click *Generate new private
   key* and download the JSON file. This is the credential the Go server uses
   to mint FCM access tokens. Keep it secret; it is never sent to the app.

No `google-services.json` is downloaded: the app reads the four General values
from the server at runtime.

## 2. Configure the server

Sign in as a race director, open **Config → Notifications** and fill in the
**Firebase Cloud Messaging (Android push)** card:

| Field | Required | Meaning |
|---|---|---|
| Enable Android push notifications | yes | Master switch for the FCM channel. |
| Firebase project ID | yes | Project ID from step 1. |
| Firebase messaging sender ID | yes | General → Cloud Messaging sender ID. |
| Firebase API key | yes | General → Web API key (the Android key). |
| Firebase app ID | yes | The Android app's App ID. |
| Service account JSON | yes | Full contents of the downloaded JSON file. Write-only: once saved it is never rendered back. |

Saving with the service-account field blank keeps the stored credential, so
the other fields can be edited without re-pasting the key. A newly pasted
service account is validated before it is stored: it must be valid JSON with a
`project_id`, `client_email` and an RSA private key in PEM form. Enabling push
is rejected with a `400` JSON error when any of the client fields or the
service account is missing, or when the stored service account cannot be
parsed. Disabling push does not require the FCM fields.

The server sends through the admin-configured **Firebase project ID** when it
is non-empty; if it is blank it falls back to the `project_id` inside the
service-account JSON.

The value is handed to the app by the public, secret-free endpoint:

```
GET /api/push/config
{"enabled": true, "firebase": {"project_id": "...", "api_key": "...", "app_id": "...", "messaging_sender_id": "..."}}
```

A half-filled configuration answers `enabled: false`; the app then hides the
feature and never blocks startup.

## 3. Register devices

The app registers its FCM token after login and on every token refresh. Both
endpoints use the app's normal credentials (admin session cookie, racer session
cookie or `X-Player-Token`) and require the usual `Origin` header on writes:

```
POST   /api/push/devices   {"token":"<fcm-token>","platform":"android","device_name":"...","app_version":"..."}  -> 200
DELETE /api/push/devices   {"token":"<fcm-token>"}                                                               -> 200
```

Tokens live in `push_devices`; re-registering refreshes the row and records
the authenticated racer id as the owner (`0` for a race-director/admin
session). `DELETE /api/push/devices` only removes a token owned by the
authenticated identity: a racer cannot delete another racer's or an admin's
device, and an admin cannot delete a racer's device. Deleting an unknown or
unowned token still returns `200` (idempotent, with no effect). A token FCM
reports as unregistered is marked `active = 0` instead of being deleted, so a
reinstall that reuses the token revives it on the next login.

## 4. Test delivery

1. Build and install the app (`flutter run`, or `flutter build apk --debug`).
2. Sign in and accept the Android 13+ notification permission prompt.
3. The server log shows a device registration; `push_devices` gains a row.
4. In **Config → Notifications → Send Test Notification**, or by finalizing a
   round, trigger a message. With Gotify unconfigured the test button sends the
   FCM channel only.
5. Check all three app states:
   - foreground → in-app banner with the title and body,
   - background → system notification in the tray,
   - terminated → tapping the notification cold-starts the app.

## 5. Known limitations

- **Android only.** APNs/iOS is out of scope; the iOS build is unaffected but
  receives nothing.
- **Token pruning is reactive.** A token is deactivated when FCM answers
  `UNREGISTERED` / `NOT_FOUND` / an invalid registration token.
- **One channel.** Notifications use the fixed channel
  `heat_race_updates` with the launcher icon. `MainActivity` creates that
  channel at startup (high importance), the manifest names it as FCM's default
  channel, and the server includes `android.notification.channel_id` in each
  message; there is no per-event channel or custom sound.
- The server must be reachable over HTTPS from the device. Cleartext traffic is
  disabled in the Android manifest.
