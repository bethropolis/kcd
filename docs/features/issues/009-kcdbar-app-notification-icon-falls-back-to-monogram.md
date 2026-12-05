# Issue 009: App notification icon falls back to a monogram

Status: open  
Priority: medium  
Area: KCDBar notification icon delivery and rendering

## User-observed behavior

After installing the latest KCDBar build, the user received a Snapchat
notification. The card displayed a gray rounded tile with the letter **S**
instead of Snapchat's application icon. The supplied screenshot confirms the
monogram fallback is still being used. The user wants the actual app icon from
the phone when it is available.

## Investigation and fix plan

The implementation report says Android notification icon bytes are fetched
through the bounded side channel, cached by the daemon, and passed to KCDBar as
`iconPath`/`iconUpdate`. Determine why that path did not produce a visible icon:

1. Capture sanitized metadata for a real Snapchat notification: whether the
   packet declares an icon, its bounded size/port/hash, and whether the side
   channel fetch succeeds. Do not log notification body or credentials.
2. Trace the exact icon through daemon fetch/cache, emitted initial/follow-up
   event, IPC decoding, DeviceStore update, path validation, file read, image
   decoding, and SwiftUI rendering. Identify the first stage where it is absent
   or invalid.
3. Confirm whether the cached daemon path is accessible to the KCDBar process
   under the actual launch/install configuration. Do not treat a path as valid
   merely because it exists in the daemon's filesystem namespace.
4. Fix the actual failure. If the phone omits icon data for Snapchat, document
   that source limitation and determine whether the protocol offers another
   trustworthy device-provided representation. Do not scrape or guess icons by
   app display name. Preserve the monogram only for genuinely absent/unusable
   icon data.
5. Add coverage for the discovered failure path (event ordering, unavailable
   daemon path, invalid image, or missing source icon as applicable), update the
   notification review report, and list the real-device retest.

## Acceptance checks

- When a phone notification carries a valid app icon, KCDBar displays that
  exact image rather than a letter fallback.
- Icon delivery works with the installed app and daemon process, not only in a
  test or developer launch environment.
- Missing or invalid icon bytes still produce a graceful fallback.
- Icon-only follow-up updates do not duplicate native notification banners or
  reset card age/order.
- No hardcoded display-name mapping, network scraping, private payload logging,
  or unrelated UI changes.

## Verification boundary

The reported Snapchat case needs a live Android phone and installed macOS app.
Keep this issue open until the user confirms the actual icon appears.

## Investigation and code change (native verification pending)

Source inspection found two state-loss paths that explain a monogram on an
otherwise icon-capable notification:

1. The daemon keyed the icon cache only by the current `payloadHash` (or
   `appName + notificationID` when no hash). A later update that omitted both
   the payload and hash could not find the icon already downloaded for that
   stable notification identity, so no `iconUpdate` was emitted.
2. KCDBar replaced a same-ID notification with the update event. If that event
   omitted `iconPath`/`payloadHash`, the card lost the previously resolved icon.

Changes:

- The daemon remembers the last validated icon path per
  `deviceID|notificationID`, reuses it for payload-less updates, and forgets it
  on cancellation. The file stays bounded (regular, 1–1 MiB).
- KCDBar preserves the existing same-ID card's icon fields when an update omits
  them; a supplied path/hash still wins.
- Added sanitized debug logs at the source/fetch/path/decode stages and
  regression tests for update reuse, device isolation, cancel cleanup, and card
  icon retention.
- No guessed app-name mapping, scraping, or synthetic logo was added.

If the next native test still shows the monogram, the remaining evidence to
collect is: Android KDE Connect version, Snapchat's per-app image/notification
privacy setting, daemon debug lines for `has_payload_hash`/`payload_size`/fetch
failure, and KCDBar path/decode diagnostics. Do not include message text.

The issue remains open until the actual Snapchat icon is visible in the
installed app.

### Checks run

`gofmt`, `go vet ./...`, `go build ./...`, focused notification icon tests,
full `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build, notification test
compilation, and `git diff --check` passed. `-race` was unavailable (no C
compiler). KCDBar/Swift was not compiled here; the native Snapchat icon test is
still required.

## macOS verification evidence — 2026-12-05

The user-provided daemon watch output confirmed, for Snapchat and WhatsApp
Business, an initial event with `payloadHash` followed by `iconPath` and
`iconUpdate: true`. The user explicitly requested rebuilding before further
triage. Codex verified commits `3bed105` and `9ea49e1` are present and rebuilt
with `./scripts/install-app.sh`; the production build completed and installed
`~/Applications/KCDBar.app`. The installed binary exists and KCDBar was running
from that path after installation.

The reported PNG exists and `file` identifies it as a valid 96x96 RGBA PNG.
Visual inspection shows a generic white upload/transfer arrow glyph, not the
Snapchat launcher logo. Thus the received image is decodable but does not meet
the user's expected app identity. `codesign -d --entitlements :-` emitted no
entitlements (in particular, no `com.apple.security.app-sandbox` entitlement).
No `notification icon` diagnostic lines were returned by the last 10 minutes of
KCDBar unified logs. The screenshot still showed the `S` monogram in the card.

Next investigation must distinguish **notification small/status icon** from the
**source application's launcher icon**. The device may be sending the former as
the protocol's notification icon. Inspect the Android/KDE Connect packet source
and available app identity/icon metadata. Do not assume a valid side-channel
image is the launcher logo. If the protocol only provides the notification
icon, document that limitation and propose the smallest safe source change or
user-visible behavior needed; do not synthesize a logo from app-name guesses.

## Android source and live delivery evidence — 2026-12-05

Live `kcd watch --events notification --json` with KDE Connect Android 1.37.5
showed both Snapchat notifications carrying:

- `payloadHash`;
- an immediate `iconUpdate: true` follow-up with a valid daemon `iconPath`.

So the daemon fetch/cache and event delivery work. The cached Snapchat file is a
valid 96×96 RGBA PNG, but its content is a generic white upload/transfer arrow
(the notification's small/status icon), not the Snapchat launcher logo.

KDE Connect Android's `NotificationsPlugin.kt` selects, in order:

1. `notification.getLargeIcon()`;
2. `notification.smallIcon`;
3. the package's legacy notification icon drawable.

It does **not** read the package launcher icon. A transient Snapchat
“Updating messages…” notification supplies the small upload/transfer glyph, so
that glyph is the authentic icon the protocol provides for that notification.
The protocol also exposes the notification key/package name in `id`, but the
desktop has no trustworthy Android launcher icon to resolve from it.

The card nevertheless still showed the **S** monogram, so the app-side path or
event merge must be verified before declaring the source limitation final. Added
temporary unified-log diagnostics:

- `KCDBar: notification icon update received`;
- `KCDBar: notification icon update applied` or
  `icon update for an unknown notification`;
- `KCDBar: loading notification icon`;
- existing invalid-path/decode messages.

If those logs appear and the card still shows the monogram, the remaining bug is
in the card render/state path. If the logs do not appear, KCDBar is not receiving
or merging the follow-up event.

The product expectation needs adjustment: KCDBar can display the notification
icon the phone supplies, but it cannot invent a launcher logo when Android only
sends a status-bar glyph.

## Native banner icon follow-up — 2026-12-05

The user confirmed the panel card now shows the source app logo, but the native
macOS notification banner still has no logo.

`UNMutableNotificationContent` has no per-notification app-icon override; the
leading banner icon belongs to the posting app (KCDBar). The supported way to
show the phone source image in the banner is an image attachment.

Implemented in `NotificationController`:

- When the initial notification carries `payloadHash` but its asynchronous
  `iconPath` follow-up has not arrived, the native banner waits up to 2 s for
  the store to receive the icon. The card is already visible immediately; only
  the native banner is delayed.
- The valid cached file (regular, 1–1 MiB) is attached with
  `UNNotificationAttachment` when posting the banner.
- If the icon never arrives, the banner posts after the bounded wait without an
  attachment; no fabricated logo is added.
- Icon-only follow-ups still do not create a second banner/sound.

This does not change macOS's leading app icon, which remains KCDBar's icon.
If the Android source only supplies the notification's small/status glyph,
the attached image will be that glyph, not necessarily the launcher logo.
Native macOS verification remains.
