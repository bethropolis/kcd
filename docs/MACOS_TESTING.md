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

The macOS mouse and keyboard backend now maps input to the optional `cliclick`
tool. `CGO_ENABLED=0 go test -p 1 ./internal/plugins/mousepad ./internal/config`,
`go vet` for those packages, and `golangci-lint run` pass. Static builds pass for
macOS arm64/amd64 and Linux amd64. Homebrew `cliclick` 5.1 was installed, and
its `-m test` mode accepted the mapped commands without performing input. Live
pointer/keyboard input is not verified because Accessibility permission is not
enabled. The backend does not currently support middle-click or scrolling.

Presenter support uses Finder desktop bounds from `osascript` and sends absolute
positions to `cliclick`. The bounds query on this Mac returned `0, 0, 3390,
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

The current candidate replaces `cliclick` as the default macOS input path with
native Core Graphics events through a CGO-free Go binding. Darwin arm64 and
amd64, plus Linux amd64, builds compile. `cliclick` remains available by
setting `[mousepad].backend = "cliclick"` and `[presenter].backend = "cliclick"`.
Native input still needs live verification; check movement, click/drag,
keyboard input, scrolling, Presenter movement, and Retina/multi-display
alignment before calling the macOS input work validated.

## Device verification

Pending: pairing, reconnect, ping, file sharing, clipboard, notifications,
volume changes, battery exchange, and ring with a KDE Connect phone on macOS.
