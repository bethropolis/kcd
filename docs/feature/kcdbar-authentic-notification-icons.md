# KCDBar authentic notification icons follow-up

## Context and priority

The notification card still shows the app-name monogram in a real Snapchat
notification after the latest KCDBar build was installed. The screenshot and
investigation history are recorded in
[`docs/features/issues/009-kcdbar-app-notification-icon-falls-back-to-monogram.md`](../features/issues/009-kcdbar-app-notification-icon-falls-back-to-monogram.md).
Read `AGENTS.md`, `handoff.md`, `bridge.md`, the notification implementation
report, and all open issue reports before implementation. This is a focused
notification icon delivery/rendering follow-up.

## Goal

Display the actual application icon supplied by the Android notification when
the source provides one. The current letter fallback is appropriate only when
the real icon is absent or unusable.

## Required investigation

Trace one real icon end to end:

1. Incoming notification packet icon-present fields and size/port/hash.
2. Bounded side-channel fetch, daemon cache write, and emitted `iconPath` /
   `iconUpdate` event.
3. IPC watch delivery and decoding in KCDBar.
4. DeviceStore notification merge and card identity/update behavior.
5. KCDBar path accessibility, file type/size validation, image decoding, cache
   lookup, and the final image/fallback rendering decision.

Use sanitized metadata only; never log message text, credentials, or private
notification contents. Confirm the daemon cache path is accessible from the
installed KCDBar process. Do not assume same-machine processes share the same
filesystem/container view without checking.

## Implementation requirements

- Fix the first proven failure in the real data path. Keep IPC changes additive
  and bounded. Prefer passing validated icon bytes or a deliberately exposed
  cache resource if daemon-local paths are not stable/accessible; protect it
  with existing ownership and size constraints.
- Keep icon fetches asynchronous and avoid blocking notification delivery.
- Preserve notification identity, age, ordering, icon cache invalidation, and
  the rule that icon follow-ups never create duplicate banners.
- Show the actual decoded app icon when valid. Keep the current monogram/system
  fallback only when the phone omits unusable icon data.
- Do not hardcode guessed app-name mappings, scrape the internet, add unrelated
  dependencies, or modify other KCDBar surfaces.
- Add/update deterministic coverage for the discovered failure, run all Linux
  capable tests/builds, and report what cannot run without native macOS.

## Acceptance and native verification

Create or update
`docs/review/kcdbar-authentic-notification-icons/IMPLEMENTATION.md` with the
actual source capability, failure point, changes, tests, and native checks.

On macOS with the installed app and paired Android phone, test Snapchat and at
least one other app whose notification carries icon data. Confirm the actual
application icon appears; test a notification with no icon and confirm graceful
fallback. Verify repeated notifications reuse the cache, content changes refresh
the icon, and the icon follow-up does not duplicate the banner or alter card
age/order. Keep issue 009 open until the user confirms the Snapchat icon is
visible.
