# kcd Handoff

Updated: 2026-12-06

## Repository and read order

This repository is the user's fork of `bethropolis/kcd`. It owns the Go KDE
Connect daemon, protocol/IPC implementation, CLI, plugins, tests, and daemon-side
macOS support. The optional native menu bar app now lives in private
[`faw7an/kcdbar`](https://github.com/faw7an/kcdbar); it is a separate IPC client
and is not built or released from this repository.

Before work, read `AGENTS.md`, this handoff, then the newest dated entry in
`bridge.md`. In the KCDBar repo, read its own `AGENTS.md`, `handoff.md`, and
`bridge.md`. The bridge is the durable Codex/OpenCode conversation channel
across sessions and machines: preserve earlier entries and append dated
instructions/findings. Do not rely on chat history alone.

## Current task — KCDBar repository split

The user explicitly asked for a private standalone KCDBar repo, including the
Swift app, its tests/resources/docs, an installer, and a KCDBar-only release
workflow. KCDBar's source history was split from `macos/KCDBar/` into the new
repo. The daemon remains here and users install it separately. The app repo is
private, so only GitHub-authorized users can access its installer and assets.

The new repo is `faw7an/kcdbar`. Its current implementation report is
[`docs/review/kcdbar-standalone-repository/IMPLEMENTATION.md`](https://github.com/faw7an/kcdbar/blob/main/docs/review/kcdbar-standalone-repository/IMPLEMENTATION.md).
The source split brief is
[`docs/feature/kcdbar-standalone-repository.md`](docs/feature/kcdbar-standalone-repository.md).
The app uses the daemon's Unix-socket IPC. Full IPC schemas remain in this repo;
app compatibility notes live in the standalone repo.

## Current checkpoint

The requested KCDBar DMG release and daemon branch synchronization are complete.
KCDBar workflow commit `d082f9a` passed main run
[47567005405](https://github.com/faw7an/kcdbar/actions/runs/47567005405) and
versioned release run
[47567305482](https://github.com/faw7an/kcdbar/actions/runs/47567305482). The
private `v0.1.0` release includes arm64 and x86_64 DMGs, ZIPs, and checksums.

Daemon `feat/macos-support` and `main` both point to pushed commit `589197e`.
The existing extraction commit `3d11627` removes `macos/KCDBar`; the feature
branch was fast-forwarded through that cleanup and then synced to main. Daemon
workflow run
[47567152284](https://github.com/faw7an/kcd/actions/runs/47567152284) passed.
Only the user's logo deletion and untracked screenshot/logo artwork remain
locally; they are untouched and uncommitted.

The extraction is implemented and pushed to both `main` branches:

- `faw7an/kcdbar`: app source/history, tests, resources, installer, app docs,
  and app-only release workflow. Latest docs commit is `d9b9106`.
- `faw7an/kcd`: daemon-only boundary, README/support docs, daemon release
  workflow, and the extraction report. Latest docs commit is `fcbff44`; the
  code/removal split is `3d11627`.
- The old KCDBar zip assets were removed from the daemon's `main-latest`. That
  release now contains only `kcd` archives and checksums. The app's private
  `main-latest` contains arm64 and x86_64 app archives plus checksums.
- `CI` and `Main build and rolling release` passed on daemon commit `3d11627`
  (run IDs `47564339245` and `47564339191`). App workflow passed on `33ff8ca`
  (run `47564263164`).
The newest documentation commits and their required workflows are complete:

- Daemon run
  [47565372684](https://github.com/faw7an/kcd/actions/runs/47565372684) passed
  for `8caf862` and published daemon-only assets to `main-latest`.
- App run
  [47565382930](https://github.com/faw7an/kcdbar/actions/runs/47565382930)
  passed for `d217957` and published both architecture archives plus checksums
  to the private `main-latest`.
- The daemon release contains Linux and macOS `kcd` archives and checksums,
  with no `KCDBar-*` assets. The private app release contains
  `KCDBar-macos-arm64.zip`, `KCDBar-macos-x86_64.zip`, and `checksums.txt`.

The repository split and release pipeline are complete. Native phone/UI checks
remain manual follow-up in the KCDBar issue queue. Preserve the local user
files: the daemon checkout still has an uncommitted deletion of
`docs/design/kcd logo .png` and untracked screenshot/logo artwork; do not stage
or discard them.

The standalone repository's first release run succeeded on arm64 and x86_64 and
published both archives with SHA-256 checksums. Current changes remove the
duplicate Swift package, app installer, KCDBar feature/review/issue copies, and
KCDBar job from this repo's release workflow. Keep daemon Go tests, macOS Go
tests, Darwin-specific code, SFTP, configuration, CLI, and daemon release
builds. The root release workflow should publish daemon/CLI archives only.

## Coordination rules

- The user asked Codex not to make code changes unless explicitly authorized.
  This repository split is authorized by the current request.
- For later implementation requests, write/update a detailed `docs/feature/`
  brief and pass it through `bridge.md` for OpenCode unless the user explicitly
  asks Codex to implement.
- Check `docs/review/` and `docs/features/issues/` before implementation or
  review. Preserve issue history; keep app issues in `faw7an/kcdbar`, except
  cross-cutting daemon issues such as SFTP lifecycle issue 006.
- Record implementation and actual checks in
  `docs/review/<feature>/IMPLEMENTATION.md`.
- Assume OpenCode may work in an isolated Linux container. Run every relevant
  Linux-capable check; list only native macOS/physical-phone checks it cannot
  perform. Current Codex host may have macOS/Swift, but do not claim device/UI
  validation that was not performed.
- Preserve unrelated working-tree changes. At handoff, the user's logo artwork
  changes and screenshot may be uncommitted; inspect `git status` and do not
  stage them into daemon commits.

## Daemon macOS and SFTP state

Daemon-side macOS support remains here. Read [`docs/MACOS_SUPPORT.md`](docs/MACOS_SUPPORT.md)
and [`docs/MACOS_TESTING.md`](docs/MACOS_TESTING.md) before daemon work.

SFTP state, lifecycle, host-key pinning, and the user's manual results remain
tracked in `docs/features/issues/006-sftp-bar-stale-mounted-action-after-reconnect.md`
and the SFTP feature/review docs. Do not move SFTP implementation into KCDBar.

## Verification for this extraction

- KCDBar standalone `swift test -c release`: 67 tests passed locally.
- Standalone app bundle build and strict ad-hoc signature verification passed
  locally.
- Standalone GitHub Actions run 47563637979 passed both architecture test/build
  jobs and published `main-latest`; see the report linked above.
- Daemon commit 3d11627 is pushed. CI run 47564339245 and release run 47564339191
  passed Go tests, lint, GoReleaser validation, Darwin tests, integration tests,
  and all static daemon builds. The daemon rolling release has only daemon
  archives; stale KCDBar assets were deleted.

## Update — macOS Bluetooth planning and local uninstall (2026-12-07)

The latest daemon-side Bluetooth transport request is planning-only. The detailed
OpenCode implementation brief is [`docs/feature/macos-bluetooth-transport.md`](docs/feature/macos-bluetooth-transport.md), and its dated coordination entry is in `bridge.md`. OpenCode should begin with the Phase 0 feasibility spike and stop for review before implementation. The plan records security gates, current lifecycle defects, platform split requirements, staged implementation phases, and validation expectations. No daemon code was changed for that planning request.

The user ran both `scripts/uninstall.sh` and `scripts/uninstall-macos.sh` on macOS. `uninstall.sh` detects Darwin and immediately delegates to `uninstall-macos.sh`, so both commands intentionally perform the same macOS uninstall. The displayed success message means it attempted to unload the `io.github.bethropolis.kcd` LaunchAgent and removed `~/.local/bin/kcd` and its plist when present. Config and paired-device state remain unless `--purge` is supplied. The first bare `uninstall.sh` invocation failed because the current directory is not searched for executables by zsh; use `./uninstall.sh` or `./uninstall-macos.sh` from `scripts/`.

This uninstall only targets the source-installed daemon at `~/.local/bin/kcd` plus that LaunchAgent. After the user's run, read-only inspection found no `kcd` in `PATH`, no installed `~/.local/bin/kcd`, and no LaunchAgent, but PID 80461 was still running as `./bin/kcd daemon` from this repository's `bin/kcd`. It was started manually (its parent is shell PID 65379), so `launchctl bootout` cannot stop it. Stop it with Ctrl-C in the terminal where it was started, or `kill 80461`; do not remove the repository's build artifact unless the user wants the checkout cleaned too. A future uninstall-script improvement could detect/stop a manually launched daemon, but no script code was changed. Do not purge config/state unless requested.

Working tree at this handoff: `bridge.md` has the latest planning entry; preserve the user's deleted `docs/design/kcd logo .png` and untracked screenshot/logo artwork. The Bluetooth plan and OpenCode brief are untracked local files and have not been committed or pushed. Do not stage unrelated artwork.

### Phase 0 Bluetooth feasibility prep (2026-12-07)

Phase 0 is prepared but not executed: this container has no macOS frameworks,
Bluetooth radio, Android phone, or Go toolchain, so no go/no-go is claimed. The
report is
[`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`](docs/review/macos-bluetooth-transport/IMPLEMENTATION.md);
it has the re-verified checkout facts, the eight-question decision table, the
permission matrix, RFCOMM/bond-gate procedures, and a throwaway purego spike.
A dated Mac-test request for Codex is in `bridge.md`; Codex should run the eight
checks on the Mac, fill the decision table, append results, and stop for review
before Phase 1 or Phase 3.

### Phase 1 authorized (2026-12-07)

The user authorized Phase 1 and Phase 2 while Codex runs the Phase 0 Mac tests.
Phase 1 is in progress: cert/pin validation before device mutation, a
no-mutation regression test, bounded `UnregisterProfile`, BlueZ owner-change
re-registration with fakeable lifecycle seams, and the `AGENTS.md` package-map
correction. Phase 0 evidence is still required before Phase 3/4/5.

### Phase 1 complete (2026-12-07)

Phase 1 is implemented: cert/pin validation precedes device mutation with a
no-mutation regression test (including saved `devices.json` bytes), bounded
`UnregisterProfile`, BlueZ owner-loss/return monitoring with bounded
re-registration and fakeable tests, and the `AGENTS.md` package-map fix. Linux
tests, vet, lint, and Linux/Darwin static builds pass; `-race` is unavailable
because the container has no C compiler. Next is Phase 2 (platform split and
macOS unsupported stub); Phase 0 Mac evidence still gates Phase 3/4/5.

### Phase 2 complete; Phase 3–7 plans (2026-12-07)

Phase 2 is committed as `6746e1b`: platform split with Linux BlueZ and
macOS/other typed `ErrUnsupported` stubs, `Backend()`-aware doctor, non-fatal
daemon startup, `Close`/re-register serialization, and `deliverConn` tests.
Linux tests/vet/lint and Linux/Darwin CGO-disabled builds pass. Phase 3–7 plan
documents are under `docs/review/macos-bluetooth-transport/`; they are planning
only. Phase 3+ remains gated on the Phase 0 Mac/Android evidence. Codex should
also test the existing `packaging/io.github.bethropolis.kcd.plist` LaunchAgent
for the permission context; the brief's “no launchd packaging” line is stale.
