# Choosing which device a clipboard/quick action goes to (daemon + CLI side)

Companion plan for KCDBar: `../kcdbar/docs/feature/kcdbar-target-device-picker.md`.

## Findings (2026-12-13)
- Daemon routes always take an explicit `deviceId`; the daemon never picks a device. The wrong-target behavior is client-side.
- CLI (`cmd/kcd/cli_device.go` `resolveDeviceID`): with no argument it picks the device only if exactly one is paired+connected, otherwise errors "multiple devices connected (...) — pass a device ID". Correct, but it makes users type 32-char IDs.
- Confirmation text names only the ID (`Clipboard pushed to 2b865a...`), so the user cannot tell who received it.
- KCDBar (see its plan) sends to "the first connected device" unless a media carousel selection exists.

## Goals
1. After any device-targeted action, output names the recipient (name + short id).
2. Users can choose a device by name, not only by ID.
3. Interactive terminals get a picker when several devices are connected; scripts keep the strict error.
4. Clients (KCDBar) can show who received a push without an extra lookup.

## Tasks (exact files)
1. `cmd/kcd/cli_device.go` `resolveDeviceID`: accept the positional arg as ID, ID prefix (>=6 chars, must be unique), or device name (case-insensitive, must be unique among paired devices). Ambiguous → error listing candidates as `name (id)`. Unknown → "no device matches %q". Tests: id, prefix, name, ambiguous name, ambiguous prefix, unknown.
2. Same function: when no arg, several candidates, and stdin+stdout are terminals (`termcolor`'s TTY check or `golang.org/x/term` is NOT available as a dependency: use `os.ModeCharDevice`, no new dependency), print a numbered list `1) itel RS4  2) BETHRÖ` to stderr and read a choice from stdin; non-TTY keeps today's error (now listing `name (id)` instead of bare IDs). Test with injected reader/writer.
3. `cmd/kcd/cli_clipboard.go` and the `deviceActionCmd` okMsg path (`cli_device.go`): print `Clipboard sent to itel RS4`; image: `Clipboard image sent to itel RS4 (clipboard-….png)`. Needs the name: resolve from `cl.Devices()` result already fetched in `resolveDeviceID` (return a small struct `{ID, Name}`), no extra IPC call.
4. IPC additive: `ClipboardPushResponse` (`internal/ipc/proto.go`) gains optional `deviceId`, `deviceName`; always return data for text too (`{"kind":"text",...}`). Today text returns no data; `pkg/client.ClipboardPushResult` already maps empty data to `kind:"text"`, so this is compatible. Fix the review item from bridge.md here too: empty clipboard returns `{"kind":"none"}` and the CLI prints `Clipboard is empty; nothing sent`. Update `docs/IPC_PROTOCOL.md`, `docs/schema/ipc.schema.json`, `docs/CLI.md`.
5. Examples (`cmd/kcd/help_examples.go`, if present): `kcd clipboard "itel RS4"`.
6. Out of scope: a daemon-side "default device" (would be hidden state and violate the explicit-target design).

## Constraints
- No new dependency. IPC additive only. Non-TTY behavior and exit codes unchanged (still an error when ambiguous).
- Never print or log clipboard contents.

## Verification
```bash
gofmt -l . && go vet ./... && golangci-lint run ./cmd/... ./internal/ipc/... ./pkg/...
CGO_ENABLED=1 go test -race -count=1 ./cmd/... ./internal/ipc/... ./internal/daemon/... ./pkg/client/...
# manual with two connected phones:
./bin/kcd clipboard                 # TTY: numbered picker; piped: error listing name (id)
./bin/kcd clipboard "itel RS4"      # "Clipboard sent to itel RS4"
```
