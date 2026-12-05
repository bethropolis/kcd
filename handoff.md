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
