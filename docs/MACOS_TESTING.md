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
- Cross-platform vet, build, and lint results will be recorded after the
  baseline rerun with the short-socket and OS-specific test fixes.

## Device verification

Pending: pairing, reconnect, ping, file sharing, clipboard, notifications,
volume, battery, and ring with a KDE Connect phone on macOS.
