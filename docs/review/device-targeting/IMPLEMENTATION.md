# Implementation: device targeting (daemon/CLI)

Implemented 2026-12-13 from `docs/plans/device-targeting.md`, on user go-ahead,
in parallel with the KCDBar companion (`../kcdbar/docs/feature/kcdbar-target-device-picker.md`).
Targeting code landed in commit `9cb76ba` on branch `dev` (together with the
clipboard-image prerequisites it builds on).

## Changes

- `cmd/kcd/cli_device.go`: `resolvedDevice{ID, Name}` + `resolveDevice` /
  `resolveDeviceWithIO` (injected stdin/stderr/interactive for tests).
  Explicit arg: plausible full ID (`protocol.ValidDeviceID`) returns without
  IPC; otherwise paired devices match by exact ID, then unique prefix
  (≥6 chars), then unique case-insensitive name. Ambiguous →
  `multiple devices match %q: name (id), …`; unknown → `no device matches %q`.
  No arg: sole paired+connected wins; several + stdin&stdout TTY
  (`os.ModeCharDevice`, no new dependency) → numbered list on stderr, choice
  read from stdin; non-TTY → error listing `name (id)`. `resolveDeviceID`
  remains a thin wrapper, so battery/connectivity/contacts/volume callers are
  unchanged. `deviceActionCmd` prints `<okMsg> to <Name>` when a name is known.
- `cmd/kcd/cli_clipboard.go`: `Clipboard sent to <Name>` /
  `Clipboard image sent to <Name> (<file>)`; precedence reply `deviceName` >
  resolved name > ID. Empty clipboard unchanged (`Clipboard is empty; nothing
  sent`). `ArgsUsage` is now `[device]` (also in `deviceActionCmd`).
- `internal/ipc/proto.go`: `ClipboardPushResponse` gains optional
  `deviceId`/`deviceName`. `internal/daemon/ipc_routes_clipboard.go` returns
  data on every outcome — text is now `{"kind":"text","deviceId":…,"deviceName":…}`
  — including `none` and `image`.
- `pkg/client/client_actions.go`: `ClipboardPushResult` decodes the new
  fields; absent data still defaults to `kind:"text"` (old-daemon compat).
  `ClipboardPush` signature unchanged.
- Docs: `docs/IPC_PROTOCOL.md`, `docs/schema/ipc.schema.json`, `docs/CLI.md`.
  The `kcd clipboard "itel RS4"` help example (already in tree) is kept; the
  help-example guard tests allow quoted device names.

## Tests

- `cmd/kcd/cli_device_test.go`: full-ID fast path (incl. unreachable daemon),
  unique prefix, ambiguous prefix/name, case-insensitive name, exact-beats-
  prefix, unpaired rejection, short-arg, unknown; no-arg single/multi
  non-TTY (lists `Phone (phone1), Tablet (phone2)`), TTY picker valid and
  invalid (out-of-range, zero, non-numeric, EOF); `deviceActionCmd` named vs
  plain output.
- `pkg/client/client_test.go`: text/image/none decode with device fields,
  omitted data → text.
- Daemon route tests (`TestClipboardPushTextReturnsData` replaces the old
  byte-compat expectation; image/none assert device fields).

## Verification actually run (2026-12-13, primary re-run, macOS arm64)

```sh
CGO_ENABLED=1 go test -race -count=1 ./cmd/kcd/... ./internal/ipc/... ./pkg/client/...
# ok cmd/kcd, ok internal/ipc, ok pkg/client
go test ./internal/daemon/ -run TestClipboardPush -count=1 -v   # 4/4 PASS
gofmt -l <touched files>                                        # clean
go vet ./cmd/kcd/... ./internal/ipc/... ./internal/daemon/... ./pkg/client/...  # clean
golangci-lint run ./cmd/kcd/... ./internal/ipc/... ./internal/daemon/... ./pkg/client/...  # 0 issues
CGO_ENABLED=0 go build -trimpath -o <tmp>/kcd-targeting-test ./cmd/kcd           # ok, Mach-O arm64
```

Not run: live two-phone CLI checks (`kcd clipboard "<name>"`, TTY picker
against a real daemon with two connected phones) — manual, per the plan.
No new dependency was added; IPC changes are additive only; clipboard content
is never printed or logged.
