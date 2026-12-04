# Issue 001: reject incomplete SFTP host-key state

Status: fixed  
Priority: high  
Area: `internal/plugins/sftp/hostkey.go`

## Finding

`hostKeyStore.loadLocked` accepts a version-1 JSON object with no `devices`
field, or with `"devices": null`, then initializes an empty map. The next call
to `verify` enrolls the offered key and saves that empty/new map. If the file
contained trusted pins that were lost or the state file was structurally
damaged, this silently discards the trust set and accepts a new host key. That
contradicts the fail-closed behavior documented for corrupt pin state.

Relevant code: `internal/plugins/sftp/hostkey.go`, `loadLocked`, especially the
nil-map normalization after JSON decoding.

## Reproduction

1. Create `sftp_host_keys.json` containing `{"version":1}` or
   `{"version":1,"devices":null}`.
2. Call `verify` for a device with any valid SSH public key.
3. Current behavior succeeds, enrolls the key, and replaces the file.

The existing tests cover invalid JSON, unknown versions, and an invalid
base64 key, but not a missing or null `devices` field.

## Required fix

- Treat a missing or null `devices` map in an existing file as corrupt state
  and fail verification closed. Keep a genuinely empty object (`"devices":{}`)
  valid.
- Do not modify the malformed file on verification failure.
- Add tests for missing and null maps that assert verification fails and the
  original file bytes remain unchanged. Include reset behavior so unpair cannot
  accidentally convert malformed state into an apparently successful trust
  reset.
- Re-run the SFTP tests and full Linux test suite; compile the Darwin test
  target as described by `AGENTS.md`.

## Verification boundary

This is a code-level state parsing issue and is testable in Linux. It does not
require a Mac or phone.

## Resolution

`hostKeyStore.loadLocked` now rejects a version-1 file whose `devices` field is
missing or null. It no longer normalizes nil to an empty map, so verification
fails closed and the malformed bytes are left untouched. An explicit
`"devices":{}` remains valid.

Regression coverage was added in `internal/plugins/sftp/hostkey_test.go`:

- `TestHostKeyStoreRejectsIncompleteDevicesMap` covers both `{"version":1}` and
  `{"version":1,"devices":null}`, asserts `verify` and `reset` fail, and checks
  the file bytes are unchanged.
- `TestHostKeyStoreAcceptsExplicitEmptyDevicesMap` verifies the valid empty-map
  form still enrolls a first key.

Checks run:

- `go test -count=1 ./internal/plugins/sftp` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` and
  `go test -c ./internal/plugins/sftp` — pass.
- `gofmt -l ./cmd ./internal ./pkg` — no output.

No manual Mac or phone check is required for this issue.
