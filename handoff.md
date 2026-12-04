# KCD Handoff

Updated: 2026-12-04

## Active feature

Continue the native macOS SFTP lifecycle and SSH host-key continuity work.
OpenCode should implement the brief in
[`docs/feature/sftp-macos-lifecycle.md`](docs/feature/sftp-macos-lifecycle.md).
The required implementation record belongs at
[`docs/review/sftp-macos-lifecycle/IMPLEMENTATION.md`](docs/review/sftp-macos-lifecycle/IMPLEMENTATION.md).

## Read first

1. [`AGENTS.md`](AGENTS.md) for repository invariants and the OpenCode workflow.
2. This handoff for current task and repository state.
3. [`docs/feature/sftp-macos-lifecycle.md`](docs/feature/sftp-macos-lifecycle.md)
   for scope, desired behavior, tests, and device checks.
4. [`docs/MACOS_TESTING.md`](docs/MACOS_TESTING.md) for observed results and
   unresolved verification; [`docs/MACOS_SUPPORT.md`](docs/MACOS_SUPPORT.md)
   for supported macOS behavior.
5. Relevant SFTP implementation, starting at `internal/plugins/sftp/` and
   following call sites in daemon startup/shutdown, unpair, and CLI routes.

If instructions disagree with implementation details, inspect the code and
preserve the invariants in `AGENTS.md`. Update this handoff when the active
feature changes; do not keep stale task-specific instructions here.

## SFTP state at handoff

- `backend = "auto"` selects native WebDAV over NetFS on macOS and SSHFS on
  Linux. Explicit SSHFS remains available on macOS.
- Read-only mounting and browsing succeeded with an iTel RS4. macOS writes are
  opt-in pending real-device verification; Linux retains its writable default.
- Native mounts own an in-memory SSH/SFTP session, loopback HTTP/WebDAV server,
  listener, and random WebDAV credentials. These cannot resume after daemon
  restart. Startup cleanup attempts to release stale kcd-owned mounts; a prior
  restart detached the volume and the phone was offline when fresh credentials
  were requested.
- SSH host-key consistency is checked only within one mount lifetime. Pins are
  not persisted per paired device, and key stability after phone restart is
  unknown.
- Device disconnect/unpair cleanup, restart recovery, large transfers, and
  writable operations still need manual device verification. See the feature
  brief for the exact checks and acceptance criteria.

## Working tree and branch

At handoff, `feat/macos-support` includes commit `b69ae80` with the native media
and SFTP work plus the SFTP feature brief. Check `git status` and recent commits
before editing; preserve any new user changes. Do not assume a clean tree or
reset it.

## Completion and review

Implement only the scoped feature. Run the relevant automated checks and report
what ran and what failed. Do not claim manual Mac/device checks that were not
performed. Before handing back, create
`docs/review/sftp-macos-lifecycle/IMPLEMENTATION.md` describing behavior,
security and compatibility decisions, files changed, tests/checks and their
results, and outstanding manual verification. Update `docs/MACOS_TESTING.md`
and relevant user docs to match actual results. Stop for user review; do not
push or merge unless separately asked.
