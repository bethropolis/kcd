# macOS Testing Log

## Baseline

Environment: macOS arm64, Go 1.26.11. The repository pins Go 1.26.10; the
available 1.26.11 toolchain is patch-compatible. Tests have not yet been run
against a KDE Connect phone.

- `gofmt -l .`: no files reported.
- `CGO_ENABLED=0 go test -p 1 ./...`: failed on existing Darwin assumptions.
  - CLI IPC tests and `internal/ipc` watch tests create socket paths under
    macOS's long `/var/folders/...` temporary directory; `listen`/`dial`
    returns `invalid argument`, or the socket never appears.
  - `TestReconnectFollowsSightedAddress` cannot bind `127.0.0.2` on this host.
  - `TestBindTCPListenerExplicitFails` assumes a second bind to the selected
    port must fail; the macOS result did not meet that assumption.
  - `TestAdvertiseOnlyJSONReportsBothTransitions` timed out waiting for
    `broadcast_start`.
- After the Darwin fixes:
  - `gofmt -l .`: no files reported.
  - `CGO_ENABLED=0 go test -p 1 ./...`: passed on macOS arm64.
  - `CGO_ENABLED=0 go test -tags integration -p 1 -count=1 ./internal/integration/...`: passed on macOS arm64.
  - `CGO_ENABLED=0 go vet ./...`: passed on macOS arm64 and cross-targeted Linux amd64.
  - `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./...`: passed.
  - `GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/kcd`: passed.
  - `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/kcd`: passed.
  - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/kcd`: passed; `file` reports a statically linked ELF executable.
  - Installer shell syntax, plist lint, `git diff --check`: passed.
  - `golangci-lint run` (2.15.0): passed.
  - `goreleaser check` (2.20.3): passed.
  - `nix flake check` was not run. Homebrew has no Nix formula; the documented macOS setup is a multi-user installation requiring administrator authentication.

The macOS host reports `osascript`, `pbcopy`, `pbpaste`, `afplay`, and `pmset`
at their expected system paths. AppleScript argument passing with a leading
hyphen, quotes, and emoji was checked without displaying a notification; volume
and mute queries returned values on this Mac.

SFTP platform code was added after the checks above. The SFTP package tests pass
on macOS arm64, and its tests cross-compile for Linux amd64 and macOS amd64 and
arm64. This host does not have `sshfs` or macFUSE installed, so mounting,
browsing, and unmounting a phone share has not been verified. The mount table
recognizes macFUSE's `macfuse`/`macfuse_*` names and the legacy `osxfuse` name;
the mount and unmount behavior still needs confirmation against an installed
driver and SSHFS package.

An earlier mouse and keyboard implementation mapped input to the optional
`cliclick` tool. `CGO_ENABLED=0 go test -p 1 ./internal/plugins/mousepad ./internal/config`,
`go vet` for those packages, and `golangci-lint run` pass. Static builds pass for
macOS arm64/amd64 and Linux amd64. Homebrew `cliclick` 5.1 was installed, and
its `-m test` mode accepted the mapped commands without performing input. Live
pointer/keyboard input is not verified because Accessibility permission is not
enabled. The backend does not currently support middle-click or scrolling.

The earlier Presenter implementation used Finder desktop bounds from
`osascript` and sent absolute positions to `cliclick`. The bounds query on this Mac returned `0, 0, 3390,
1080`; `system_profiler` reports a Retina built-in display plus an external
display. Finder bounds are passed through without a Retina multiplier, and the
fake-runner tests cover parsing, negative display origins, cursor arguments,
clamping, malformed input, and update coalescing. Real cursor movement was not
performed, so coordinate alignment across Retina and multiple displays remains
unverified. `CGO_ENABLED=0 go test -p 1 -count=1 ./...`, `go vet ./...`,
`golangci-lint run`, and static Darwin arm64/amd64 plus Linux amd64 builds
passed after this change. The integration suite was attempted separately but
could not complete: a running kcd daemon already owns port 1716, and pairing
tests failed with `device not found`. The active daemon was left running.

The active implementation uses native Core Graphics events through a CGO-free Go
binding and does not require an external pointer utility. Darwin arm64 and amd64,
plus Linux amd64, builds compile. The user confirmed pointer movement, clicks,
and Presenter movement. Scroll, keyboard input, drag, and Retina/multi-display
alignment still need live checks. The previous working `cliclick` implementation
is preserved in commit `9bb953d` as a rollback checkpoint.

The macOS LockDevice path uses `pmset displaysleepnow`. It was not run during
implementation because it sleeps the active display. Verify it manually with
the immediate-password-after-sleep setting enabled; unlock and state reporting
remain unsupported. The Android app does not send LockDevice requests; use a
paired desktop peer that supports the plugin to exercise the local Mac path.

## Device verification

Pending: pairing, reconnect, ping, file sharing, clipboard, notifications,
volume changes, battery exchange, and ring with a KDE Connect phone on macOS.
