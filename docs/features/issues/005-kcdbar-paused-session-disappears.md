# Issue 005: paused media session disappears from KCDBar

Status: open  
Priority: high  
Area: MPRIS paused-state propagation and KCDBar media eligibility

## User-observed behavior

The user reports that pausing media still makes the media player disappear from
the bar. The intended behavior is to keep a real, resumable session visible so
the user can press Play. Codex has not independently reproduced this on a
physical phone.

## Investigation findings

The current eligibility functions in
`macos/KCDBar/Sources/KCDKit/DeviceStore.swift` accept a stopped-playing session
only when `playbackStatus` equals `Paused`. Corresponding unit tests explicitly
add this field to their synthetic paused payloads.

The KDE Connect MPRIS packet schema documents `isPlaying`, `playerList`, and
capability fields such as `canPlay`/`canPause`; it does not define a
`playbackStatus` field. See the
[KDE Connect protocol schema](https://github.com/KDE/kdeconnect-meta/blob/work/protocol-schemas/protocol.md).
The daemon stores `PlaybackStatus` as an optional extension and does not merge
it from previous metadata in `mergeMissingRemoteMetadata`. A protocol-shaped
pause update with `isPlaying: false` and no `playbackStatus` can therefore make
the device ineligible even though its remote player session remains present.
This is a strong likely cause, but verify a real/captured phone packet and
event sequence before finalizing the fix.

The daemon already treats a player-list prune as explicit session closure and
publishes an empty `mpris.update`; `DeviceStore` clears `device.media` for an
empty player/title event. Eligibility should use this lifecycle signal instead
of treating `isPlaying == false` as session closure or requiring the
nonstandard status string.

## Required investigation and fix plan

1. Confirm the currently running KCDBar build includes the latest source. Record
   its path/version/build timestamp and compare it with the implementation
   being tested. A stale installed app can hide correct source changes.
2. Capture or inspect the phone's pause update and following `mpris.update`.
   Record which protocol fields are present, especially `player`, `title`,
   `isPlaying`, `canPlay`, `canPause`, `canControl`, and `playbackStatus`. Do not
   log message content or other private data.
3. Trace `internal/plugins/mpris/handle.go` and its remote-state/player-list
   lifecycle. Confirm that the session remains in the phone's player list when
   paused and that only an actual player-list prune (or explicit empty session
   update) clears it. If daemon behavior differs, correct it without inventing
   a pause/close signal.
4. Replace duplicated UI eligibility checks in
   `DeviceStoreReducer.isEligibleMedia`, `topMedia`, and
   `KCDBarApp.updateStatusButton` with consistent protocol-backed session
   semantics. Keep a connected, paired device's real paused session visible
   while it remains in the active player/session lifecycle and has enough
   metadata for a useful card. Require the actual `canPlay`/control capability
   needed for resume; do not require `playbackStatus == "Paused"`. Preserve the
   explicit empty-session/player-list-prune path so closed players disappear.
5. Add protocol-shaped tests with `isPlaying: false` and no `playbackStatus`,
   directly and through an `mpris.update` event. Cover pause retention, Play
   enablement when `canPlay` is true, disconnected/unpaired exclusion, explicit
   empty update/player-list prune removal, and fallback selection. Replace or
   correct tests that accept a paused session without proving resume works.

## Acceptance checks

- Pause a controllable phone player. The card and track metadata remain visible;
  Play is available and resumes the same session.
- Confirm the payload need not contain `playbackStatus: "Paused"` for this to
  work.
- Close/stop or remove the media session so the phone prunes it from
  `playerList`; the card disappears. No stale track remains indefinitely.
- Disconnect or unpair the device; it is excluded and a valid carousel selection
  is chosen.
- Run platform-independent tests and all Linux-capable checks. Retest on macOS
  with a real phone and document exact setup/results; do not mark the issue fully
  verified without it.

## Verification boundary

Unit tests can verify protocol-shaped pause payloads and reducer/lifecycle
behavior. A real phone pause/resume and player-list lifecycle check requires
macOS and a paired device.

## Resolution (code change, native verification pending)

- KCDBar eligibility no longer reads `playbackStatus`. A connected paired device
  with a non-empty player/title is eligible when it is playing or reports
  `canPlay`/`canControl` for resume. An explicit empty `mpris.update` (player-list
  prune) still clears `device.media` and removes the card.
- `topMedia`, `mediaChoices`, and `KCDBarApp.updateStatusButton` now use the
  shared `DeviceStoreReducer.isEligibleMedia` rule.
- The daemon accepts protocol-shaped sparse pause packets with
  `isPlaying: false` and no `playbackStatus`, and merges missing metadata,
  volume, and resume capabilities from the previous state. It stores an inferred
  status extension for compatibility but KCDBar no longer depends on it.
- Tests use paused payloads without `playbackStatus`, with `canPlay`/`canControl`
  true, and exclude a paused session without resume capability. The MPRIS
  regression covers a sparse pause packet and capability preservation.

Checks run:

- `gofmt -l ./cmd ./internal ./pkg` — no output.
- `go test -count=1 ./internal/plugins/mpris ./internal/plugins/sftp` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- `go vet ./...`, `go build ./...` — pass.
- Darwin arm64 `go build ./...` and `go test -c` for mpris — pass.

Swift tests and real pause/resume with a phone remain for the user's Mac. The
issue stays open until the card remains visible and Play resumes the same
session on the bar.
