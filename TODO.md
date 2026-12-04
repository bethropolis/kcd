# TODO

## Planned

- Add a `kcd command-add <name> <command>` helper for registering a local RunCommand entry without editing `kcd.toml` manually. Preserve existing config and make the command available to the phone.

## macOS verification

- Test local screen locking from a paired desktop peer that supports LockDevice. The stock Android app does not send LockDevice requests; macOS must require a password immediately after sleep for `pmset displaysleepnow` to lock.
- Verify the implemented native macOS SFTP lifecycle, host-key continuity,
  large-transfer, and writable-mode behavior using the checklist in
  `docs/review/sftp-macos-lifecycle/IMPLEMENTATION.md`.
- Verify the KCDBar media carousel, inline notification replies, and volume HUD
  using `docs/review/kcdbar-premium-media-notifications-volume/IMPLEMENTATION.md`.
- Verify native Mousepad scrolling, keyboard input, dragging, and Retina/multi-display alignment. Pointer movement and clicking have been confirmed; Presenter movement has also been confirmed.
- Complete the remaining macOS phone interoperability checks in `docs/MACOS_TESTING.md`.

## Deferred

- Digitizer input. The current implementation depends on Linux `uinput`.
- Three- and four-finger horizontal swipe support. KDE Connect's Android client does not send finger-count gesture data, and requiring a custom phone build would make setup harder for users.
