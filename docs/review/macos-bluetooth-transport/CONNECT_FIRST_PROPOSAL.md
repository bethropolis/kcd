# Proposal: establish macOS Bluetooth baseband before SDP

Status: proposal only, not implemented.

## Change

Before the macOS backend starts its SDP service query, check the paired device's
current `isConnected` state. If false, look up the `IOBluetoothDevice` on the
bridge's locked Objective-C run-loop thread and call the synchronous selector
`openConnection:withPageTimeout:authenticationRequired:` with a nil target, a
page timeout of 16,000 HCI slots (10 seconds at 0.625 ms per slot), and
authentication disabled, matching the passing hardware probe. Then re-read
`isConnected`. Continue to SDP only when `IOReturn` is zero and the device
reports connected.

The call must run through the bridge run loop. Use a 12-second context deadline
for queuing and waiting, allowing up to 10 seconds for the native page timeout
plus scheduling overhead. Because the native selector is synchronous, context
cancellation cannot interrupt it after invocation. If the caller cancels while
the selector is running, do not begin SDP or Dial after the operation completes.
Return a typed cancellation/timeout error to the caller.

## Error handling

- Device lookup failure returns immediately and does not start SDP.
- A nonzero `IOReturn`, a queue timeout, or `isConnected == false` after the
  selector returns a typed connect-first error containing the status and
  elapsed time. Do not continue to SDP and do not retry automatically.
- A caller cancellation before the run-loop closure starts prevents the native
  call. Cancellation while it is executing is observed on return, and prevents
  the later SDP/Dial stages.
- Preserve the existing already-connected path and proceed directly to SDP.
- Keep logging limited to elapsed time, status, and connection state. Do not
  log device names, addresses, identities, or certificates.

## Tests required before implementation is accepted

- Already-connected device skips `openConnection` and proceeds to SDP.
- Disconnected device invokes the exact selector on the bridge thread with nil
  target, 16,000 slots, and authentication disabled, then proceeds only after
  success and connected state.
- Device lookup error, nonzero `IOReturn`, and successful status with
  disconnected state each fail before SDP.
- Queue timeout/cancellation before invocation skips the selector.
- Cancellation while the synchronous selector is running prevents subsequent
  SDP/Dial once the selector returns.
- Concurrent calls for the same device serialize and cannot start duplicate
  baseband opens.
- Darwin hardware check records pre-state, `IOReturn`, elapsed time, post-state,
  and whether SDP/RFCOMM and mux version proceed. Repeat both from disconnected
  and already-connected states.

## Evidence and limits

One native attempt changed `isConnected` from false to true after
`openConnection` returned `IOReturn=0` in 2.358 seconds. That same attempt
opened SDP/RFCOMM but received no phone mux version frame. Thus the evidence
supports testing this as a baseband establishment step, but does not show that
it fixes the intermittent mux startup or server accept behavior.
