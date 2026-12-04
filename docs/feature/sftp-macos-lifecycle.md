# macOS SFTP lifecycle and host-key continuity

## Purpose

Continue the native macOS SFTP work from the state recorded in
[`MACOS_TESTING.md`](../MACOS_TESTING.md). Give OpenCode an implementation
brief for making native mounts recover predictably across daemon and phone
lifecycle changes, and for retaining SSH host-key trust across separate mounts.

## Current state

- `[sftp] backend = "auto"` selects the native backend on macOS and SSHFS on
  Linux. Explicit SSHFS remains available on macOS.
- The native backend opens an SSH/SFTP session to the phone, serves a loopback
  WebDAV endpoint, and mounts it through NetFS. The HTTP endpoint requires a
  random per-mount credential, the expected Host header, and a loopback client.
- A read-only mount and Finder browse succeeded with an iTel RS4. macOS defaults
  to read-only; writes remain opt-in. WebDAV write staging and atomic replacement
  have package tests, but real phone write behavior has not been checked.
- The current process remembers the SSH host key only for the lifetime of one
  mount. It rejects a changed key after reconnecting within that mount, but a
  later mount accepts the phone's then-current key. The fingerprint is logged,
  not persisted per device.
- A prior daemon restart detached the volume. Startup cleanup finds old kcd
  WebDAV mounts and tries normal then forced unmount. A fresh credential request
  timed out because the previously paired phone was offline, so recovery was not
  verified. A daemon restart cannot resume the prior SSH session or reuse its
  ephemeral WebDAV credentials.
- Existing manual device checks still needed: disconnect/unpair cleanup, daemon
  restart behavior, large transfers, and writes.

## Desired behavior

1. A daemon restart must leave no stale, inaccessible kcd WebDAV mount behind.
   If the phone is unavailable, report that the mount needs a fresh credential
   request when the phone reconnects; do not claim that the old mount is live.
2. A phone disconnect or unpair must release the local mount and its SSH/WebDAV
   resources using the existing bounded cleanup behavior.
3. Once a device's SSH host key has been trusted, subsequent mounts must reject
   a different key, including after a phone restart or daemon restart. Trust
   must be scoped to the paired device ID and stored with restrictive
   permissions using the repository's atomic state-file conventions.
4. A first host key may be trusted only after the KDE Connect device is paired
   and the SFTP credentials came from that paired device. Never accept a key
   silently when a saved pin exists. Provide a documented recovery path for a
   legitimate phone reinstall/key rotation that requires an explicit local
   unpair/re-pair or equivalent user action.
5. Preserve the Linux SSHFS path and existing config, CLI, and IPC behavior.
   Keep payload transfer streaming and keep the native backend CGO-free.

## Implementation tasks

1. Trace SFTP credential delivery, mount creation, `OnDisconnect`, unpair, and
   daemon shutdown. Record the current ownership and identify every path that
   can leave a NetFS mount, HTTP server, listener, SSH client, or goroutine alive.
2. Define the persisted host-key pin format and location. Prefer extending
   paired-device state only if it preserves `devices.json` compatibility and
   atomic writes; otherwise use a separate versioned state file under
   `$XDG_STATE_HOME/kcd`. Do not persist the phone's SFTP password.
3. Implement pin lookup and first-use enrollment for the native SSH callback.
   Compare public key bytes or a canonical fingerprint with constant-time
   comparison where applicable. Return a clear error on mismatch without
   replacing the saved pin. Ensure persistence errors fail closed.
4. Define how explicit pin reset works. Tie it to an existing user-visible
   unpair/re-pair action if practical; otherwise add a narrowly scoped CLI
   command and document it. Never reset pins just because a mount failed.
5. Make startup stale-mount handling and runtime cleanup observable and
   idempotent. Distinguish a successfully released mount from one that remains
   mounted after normal and forced unmount attempts. Keep stale cleanup from
   removing unrelated WebDAV mounts.
6. Document recovery after restart: the mount is released when the daemon exits;
   once the paired phone reconnects, request fresh credentials and mount again.
   Do not promise transparent mount resumption unless the protocol provides a
   safe way to obtain fresh credentials.
7. Update architecture, CLI, config, and testing documentation for the final
   behavior and its limitations.

## Tests and manual verification

Add deterministic package tests for:

- pin enrollment, matching reconnect, mismatch rejection, missing/corrupt
  state, write failure, and explicit reset;
- no overwrite of an existing pin after a failed handshake;
- cleanup idempotency and failure reporting for normal and forced unmounts;
- startup cleanup matching only kcd-owned native mount names and locations;
- no change to Linux SSHFS backend selection and behavior.

Codex should run all relevant Go tests and checks that execute in Linux,
including the SFTP package tests, plus Darwin cross-build/static checks available
in the container. Do not skip runnable tests because device checks remain.
Record exact commands/results and distinguish real failures from checks that
cannot run without native macOS frameworks or a phone. Only native mount
behavior and phone interoperability belong on the user's checklist; do not
claim those checks passed from Linux.

On macOS with a paired phone, the user should verify:

1. Mount read-only, browse directories, and read files, including a large file.
2. Disconnect the phone; confirm the mount and owned resources are released.
3. Reconnect and mount again with the same host key; confirm success.
4. Simulate or use a changed SFTP host key; confirm rejection and preservation
   of the original pin.
5. Restart kcd with a mount active; confirm stale mount cleanup, then reconnect
   the phone and mount with fresh credentials.
6. Unpair and pair again; verify the documented pin reset flow.
7. Test writes only with the explicit writable setting enabled, then record
   results before considering any default change.

## Completion criteria

- Host-key trust survives mount, daemon, and phone restarts and fails closed on
  key changes.
- Mount cleanup is bounded, scoped to kcd-owned mounts, observable, and safe to
  retry.
- Restart recovery instructions match actual behavior and do not imply that an
  in-memory SSH/WebDAV session can resume.
- Linux behavior, static builds, config compatibility, and IPC/CLI contracts
  remain intact.
- `docs/MACOS_TESTING.md` records the exact Mac and phone checks completed and
  clearly leaves any unverified write behavior opt-in.
