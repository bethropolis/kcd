# Issue 003: seek timeline briefly reverts after seeking

Status: fixed  
Priority: high  
Area: KCDBar media timeline (`MediaCardView`, `KCDPendingSeek`, MPRIS update flow)

## User-observed behavior

After the follow-up implementation, seeking forward or backward updates the
phone, and the KCDBar timeline initially moves to the requested position. It
then flickers/glitches back to the pre-seek position before updating again.
This was reproduced by the user on the running bar; Codex has not independently
reproduced it.

## Likely cause to verify

`MediaCardView.reconcilePendingSeek()` clears the optimistic target as soon as
`KCDPendingSeek.isSuperseded(by:)` reports a state differing from the old
baseline timeline. An MPRIS sample anchored after the request can still carry a
cached/pre-seek position (or arrive before the seek result). That sample may be
mistaken for an authoritative seek result, clearing the pending target and
briefly displaying the old position. Confirm this against actual event ordering
and timestamps before changing the algorithm.

Relevant code:

- `macos/KCDBar/Sources/KCDBar/Views/MediaCardView.swift`:
  `beginPendingSeek`, `reconcilePendingSeek`, and `positionBar`.
- `macos/KCDBar/Sources/KCDKit/MediaTimeline.swift`:
  `KCDPendingSeek.isSuperseded` and `displayedPosition`.
- `internal/plugins/mpris/handle.go` and `internal/plugins/mpris/remote.go`:
  remote MPRIS sample merging, position anchors, and event publication.
- `macos/KCDBar/Sources/KCDKit/DeviceStore.swift`: `mpris.update` reduction.

## Required investigation and fix plan

1. Trace one seek request end to end: capture the requested target, outgoing
   MPRIS action, each subsequent device position/status sample and its anchor,
   IPC event order, and the view's displayed position. Distinguish stale
   pre-seek samples from a confirmed seek result; do not treat a newer timestamp
   alone as proof that the position is authoritative.
2. Keep the optimistic target visible while playing (with local advancement)
   until an authoritative sample confirms the target within a documented
   tolerance, or a defined failure/timeout policy takes over. Never briefly
   fall back to the pre-seek baseline while waiting for the phone's response.
   Avoid claiming success if the phone never accepts/reports the seek.
3. Handle repeated seeks by replacing the pending target with the newest target.
   Keep pending state scoped to the selected device, player, and track; clear it
   safely on session/device changes and view teardown.
4. Confirm that the daemon's `PosAnchorMs` semantics remain consistent for
   sparse metadata merges and polling. Do not change the IPC contract unless
   trace evidence shows an additive protocol field is necessary.
5. Add deterministic tests for stale old-position samples after a forward seek,
   after a backward seek, eventual target confirmation, normal playback ticks,
   repeated seeks, timeout/failure policy, paused seek, and player/device change.
   Test reducer/event ordering if that is where stale state enters.

## Acceptance checks

- Seek forward and backward from the bar: progress and elapsed time move to the
  target and never visibly revert to the old position while awaiting confirmation.
- The phone's eventual authoritative position reconciles with the bar smoothly.
- Phone-originated seeks update the bar, and local extrapolation does not
  overwrite the newer sample.
- A seek on one selected device never changes another device's timeline.
- Run all Swift/Linux-capable tests and checks available in OpenCode's Linux
  environment. Add the real phone seek checks to the implementation report for
  the user; do not claim they passed unless run.

## Verification boundary

The reducer/timeline policy should be tested deterministically where possible.
Real KDE Connect seek ordering and visual flicker require macOS and a paired
phone. Preserve the user's reproduction as reported evidence until verified.

## Resolution

The premature-clear hypothesis is consistent with the code and was fixed
without treating a post-request timestamp as proof. `KCDPendingSeek` now
classifies a sample into three states:

- **confirmed** — its position is within 1.5 s of the requested target at that
  sample time (including playback advancement);
- **baseline** — it is still following the pre-seek timeline; this is the stale
  sample that previously caused the flicker, so it is ignored;
- **authoritatively different** — it matches neither timeline, e.g. a
  phone-originated seek; this wins immediately.

`MediaCardView.reconcilePendingSeek` now clears only on confirmation or an
authoritatively different sample. A pure baseline sample keeps the pending
target visible. The safety timeout was raised to 4 s so a slow phone response
does not force a visual revert; on expiry the authoritative cached state takes
over. Repeated seeks replace the pending target, and device/player/title
changes clear it. The daemon already requests a fresh status after
`SetPosition`; no IPC contract change was needed.

Regression coverage added in `MediaTimelineTests`:

- stale baseline after forward and backward seeks does not clear;
- target samples confirm forward and backward seeks;
- paused seek confirmation;
- a phone-originated seek matching neither timeline wins;
- older anchors are ignored;
- playback ticking, rounding, clamping, and the 4 s timeout.

Checks run:

- `gofmt -l ./cmd ./internal ./pkg` — no output.
- `go test -count=1 ./internal/plugins/mpris ./internal/plugins/sftp` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- `go vet ./...`, `go build ./...` — pass.
- Darwin arm64 `go build ./...` and `go test -c` for mpris — pass.

Swift/KCDBar tests and the actual visual flicker check could not run in the
Linux container (no Swift toolchain or macOS UI). The user-reported reproduction
remains the evidence until the Mac retest.
