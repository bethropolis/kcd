# Kickoff Prompt: macOS Lock Support

**Status:** Lock support is implemented. Use [MACOS_TESTING.md](MACOS_TESTING.md)
for its manual verification limits; do not restart this kickoff task.

Paste this prompt into the next coding session.

---

Continue macOS support in the `kcd` repository. **Implement the Lock feature
for macOS only.** Presenter support is implemented in the current branch; do
not redo it. Do not start another feature after Lock without asking the user.

## Start here

1. Read `AGENTS.md` and follow its protocol, security, test, and documentation
   requirements.
2. Read `docs/MACOS_SUPPORT.md`,
   `docs/MACOS_IMPLEMENTATION_REPORT.md`, and this kickoff file.
3. Inspect `internal/plugins/lockdevice/lockdevice.go` and its tests. The Linux
   implementation uses `loginctl` to lock/unlock and query the session state.
4. Inspect `internal/daemon/plugins.go` to confirm the plugin remains
   registered on macOS, plus `internal/config/LockDeviceConfig` for the existing
   remote-unlock setting.

## Implement

- On Darwin, map a request to lock the Mac to `pmset displaysleepnow`.
- On Darwin, remote unlock is unsupported: run no command and log a clear
  warning. Preserve Linux unlock behavior and existing config compatibility.
- macOS cannot reliably report this session's lock state through the current
  backend. Respond with `isLocked: false` as the documented unknown/unlocked
  fallback, and do not invoke `loginctl` on Darwin.
- Keep command execution injectable through `internal/sysexec`. Use the
  plugin-owned context and bounded timeouts; never use the context passed to
  `Handle()` inside a goroutine.
- Do not run `pmset displaysleepnow` during development or verification: it
  changes the active display/session state. Use a fake runner to assert argv.
- Keep `CGO_ENABLED=0`; add no new dependency.

## Verify and document

- Add fake-runner tests proving Darwin lock invokes `pmset displaysleepnow`,
  Darwin unlock invokes no command, and Darwin state queries invoke no Linux
  command. Preserve tests for Linux behavior.
- Run formatting, relevant tests, `go vet`, lint, and Darwin/Linux static
  builds. State explicitly that live lock behavior was not exercised.
- Update `docs/MACOS_SUPPORT.md`, `docs/MACOS_IMPLEMENTATION_REPORT.md`, and
  `docs/MACOS_TESTING.md` with the implementation and its limits. Mark the
  Presenter code complete but retain its live pointer/Retina test gap.
- Commit only Lock support and its documentation. Then stop and ask before
  starting another feature.

## Current environment notes

- macOS arm64 host; Go 1.26.11 is available via
  `/opt/homebrew/opt/go@1.26/bin/go`.
- Presenter and remote input use native Core Graphics events; no external
  pointer utility is required. Do not change privacy settings or perform real
  pointer actions during the Lock task.
- Native SFTP mount and browse were later verified on an iTel RS4 without
  macFUSE/SSHFS. Writable transfers and large-file behavior still need tests.
- Preserve the pre-existing untracked `codegrab-output.md` and
  `docs/MACOS_IMPLEMENTATION_PLAN.md`. Stage only files belonging to this task.

The Presenter implementation and its automated checks are already in the
current branch; use the latest commit history for its exact commit ID.
