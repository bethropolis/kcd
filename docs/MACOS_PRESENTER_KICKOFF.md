# Kickoff Prompt: macOS Presenter Support

Paste the prompt below into the next coding session.

---

Continue macOS support work in the `kcd` repository. Implement **Presenter
support on macOS only** as the next feature. Do not start the Lock feature or
other macOS features in this task. When Presenter is complete, report what
works and ask before starting the next feature.

## Start here

1. Read `AGENTS.md` and follow its absolute rules and testing requirements.
2. Read `docs/MACOS_SUPPORT.md`, `docs/MACOS_IMPLEMENTATION_REPORT.md`, and
   `docs/MACOS_IMPLEMENTATION_PLAN.md` for project status and design notes.
3. Inspect `internal/plugins/presenter/presenter.go` and
   `internal/plugins/presenter/presenter_test.go`. The current code detects
   display dimensions using Linux `xdpyinfo`/`wlr-randr` and moves the pointer
   using `ydotool`/`xdotool`.
4. Inspect `internal/plugins/mousepad/cliclick.go` for the completed macOS
   input backend and `internal/sysexec` for injectable command execution.

## Implement

- Add a macOS screen-size backend. The current plan suggests querying Finder's
  desktop bounds with `osascript`; verify the output and units on this host
  before relying on it. Account for Retina scaling so the pointer coordinates
  match the coordinate system expected by `cliclick`.
- On macOS, move the pointer with `cliclick m:x,y`. Keep the Linux
  `xdpyinfo`/`wlr-randr` and `ydotool`/`xdotool` behavior unchanged.
- Make screen lookup and cursor movement injectable so tests use a fake runner
  and never control the real pointer. Avoid shell interpolation; pass values as
  argv and bound subprocess timeouts.
- Presenter input can arrive rapidly. Coalesce updates/rate-limit launches so
  the implementation does not start a subprocess for every gyroscope packet.
- Preserve the plugin contract: `Handle()` returns promptly, and worker
  goroutines must not use its canceled context. Validate peer-controlled
  numeric fields and retain the current normalized-position clamping.
- Keep `CGO_ENABLED=0`; do not add a cgo screen API or a new dependency.

## Environment and limits

- `cliclick` 5.1 is installed via Homebrew.
- macOS Accessibility permission is **not enabled**. Do not change privacy
  settings or grant that permission. Tests must use a fake runner; real pointer
  testing can only happen after the user handles the permission setting.
- The current `cliclick` mousepad backend is partial: middle-click and scroll
  are unsupported. Presenter only needs absolute pointer movement.
- `codegrab-output.md` and `docs/MACOS_IMPLEMENTATION_PLAN.md` were pre-existing
  untracked user files. Preserve them and stage only files belonging to this
  task.

## Verify and document

- Add deterministic presenter unit tests for screen-size parsing, Retina or
  scaling behavior, cursor arguments, bounds, malformed input, and coalescing.
- Run formatting, relevant tests, `go vet`, lint, and Darwin/Linux static
  builds. Report exact results; do not claim live device testing.
- Update `docs/MACOS_SUPPORT.md`, `docs/MACOS_IMPLEMENTATION_REPORT.md`, and
  `docs/MACOS_TESTING.md` with what is implemented, what passed, and what still
  needs real macOS permission/device testing.
- Commit only the Presenter work, then stop and ask approval before proceeding
  to Lock support.

Recent relevant commits: `f72fdfc` (macOS SFTP platform code), `8040baf`
(implementation report refresh), and `4266d9c` (partial `cliclick` mousepad
backend).
