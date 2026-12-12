# IOBluetooth SDP / L2CAP header review

Date: 2026-12-11 · Branch: `feature/bluetooth` · Workstream WS-F of
`docs/plans/macos-bluetooth-sdp-cache.md`.

Read-only review of the public IOBluetooth headers in `MacOSX27.2.sdk`:

- `IOBluetooth.framework/Headers/objc/IOBluetoothDevice.h`
- `IOBluetooth.framework/Headers/objc/IOBluetoothSDPServiceRecord.h`
- `IOBluetooth.framework/Headers/objc/IOBluetoothL2CAPChannel.h`
- `IOBluetooth.framework/Headers/objc/IOBluetoothUserNotification.h`

Everything below is quoted or paraphrased from those headers only. Where a
header says nothing, this document says **not documented**.

---

## 1. Refreshing or invalidating cached SDP service records

**Short answer:** the headers document no way to invalidate or clear the cached
service records. The only documented action is to start another SDP query with
`performSDPQuery:`, and the headers do not state whether that bypasses a cache.

### `performSDPQuery:` (IOBluetoothDevice.h:724-740)

> "As a result of this call, a baseband connection will be built to the device
> (if not already connected). Then, an L2CAP channel will be opened to the SDP
> server on the device. At that point, a Service Search Attribute request will
> be issued with a UUID of 0x0100 (L2CAP) and an attribute range of
> 0x0000 - 0xffff specified." (lines 727-731)

> "This function is always asynchronous. If a target is specified, when the SDP
> query is complete (or an error is encountered), the method -sdpQueryComplete:status:
> will be called on the given target." (lines 732-734)

```objc
- (IOReturn)performSDPQuery:(id)target;   // IOBluetoothDevice.h:740
```

The completion callback is declared as (IOBluetoothDevice.h:59):

```objc
- (void)sdpQueryComplete:(IOBluetoothDevice *)device status:(IOReturn)status;
```

The variant `performSDPQuery:uuids:` (IOBluetoothDevice.h:759) queries only the
listed UUIDs. Neither method's documentation mentions a cache, a cache
lifetime, or a forced refresh.

### `services` / `getServices` (IOBluetoothDevice.h:761-776)

> "The service records are only present if an SDP query has been done on the
> target object. This can be determined by calling -getLastServicesUpdate."
> (lines 764-766)

> "Instead of allowing individual clients to query for different services and
> service attributes, the system request all of the device's services and
> service attributes." (lines 769-770)

```objc
@property (readonly) NSArray *services;                                          // :775
- (NSArray *)getServices DEPRECATED_IN_MAC_OS_X_VERSION_10_7_AND_LATER;          // :776
```

`getServiceRecords` is **not documented** in this SDK: no such declaration
exists in these headers.

### `getLastServicesUpdate` (IOBluetoothDevice.h:778-785)

> "Returns the date/time of the last SDP query. If an SDP query has never been
> performed on the device, nil is returned." (lines 780-782)

```objc
- (NSDate *)getLastServicesUpdate;   // :785
```

This reports the age of the records. It does not refresh or clear them.

A public `lastServicesUpdate` property is **not documented**; the only public
accessor is `getLastServicesUpdate`. The header declares the matching private
ivar `NSDate *mLastServicesUpdate;` (IOBluetoothDevice.h:109).

### `getServiceRecordForUUID:` (IOBluetoothDevice.h:787-799)

> "This method only operates on services that have already been queried. It
> will not initiate a new query." (lines 791-792)

```objc
- (IOBluetoothSDPServiceRecord *)getServiceRecordForUUID:(IOBluetoothSDPUUID *)sdpUUID;  // :799
```

### `closeConnection` (IOBluetoothDevice.h:624-632)

> "Close down the baseband connection to the device. This method is synchronous
> and will not return until the connection has been closed (or the command
> failed)." (lines 626-628)

```objc
- (IOReturn)closeConnection;   // :632
```

The header documents only baseband-connection teardown. It says nothing about
SDP records or a cache being dropped as a result. **Not documented.**

### Related declarations

- `kIOBluetoothDeviceServicesChangedNotification` (IOBluetoothDevice.h:33) is
  declared as a notification name. The `performSDPQuery:` docs refer to clients
  "registered for SDP service changed notifications" (lines 734-735), but these
  headers document no API to register for it. **Not documented.**
- `removeServiceRecord` (IOBluetoothSDPServiceRecord.h:83-89) removes a service
  from the **local** SDP server; it is not a remote-cache operation.
- The RFCOMM open docs recommend querying first: "You should verify that the
  channel you wish to open exists on the remote device before attempting to open
  it, by performing an SDP query. This is recommended because the service might
  have been removed from the remote device or the channel assignments for the
  service could have changed..." (IOBluetoothDevice.h:350-355, repeated at
  314-319).

---

## 2. L2CAP open signatures and delegate selectors

### Open methods (IOBluetoothDevice.h)

```objc
// :249  async, PSM + delegate
- (IOReturn)openL2CAPChannelAsync:(IOBluetoothL2CAPChannel **)newChannel
                         withPSM:(BluetoothL2CAPPSM)psm
                        delegate:(id)channelDelegate;

// :222  sync, PSM + delegate ("Returns only after the channel is opened")
- (IOReturn)openL2CAPChannelSync:(IOBluetoothL2CAPChannel **)newChannel
                        withPSM:(BluetoothL2CAPPSM)psm
                       delegate:(id)channelDelegate;

// :963  async, with configuration dictionary
- (IOReturn)openL2CAPChannelAsync:(IOBluetoothL2CAPChannel **)newChannel
                         withPSM:(BluetoothL2CAPPSM)psm
               withConfiguration:(NSDictionary *)channelConfiguration
                        delegate:(id)channelDelegate;

// :933  sync, with configuration dictionary
- (IOReturn)openL2CAPChannelSync:(IOBluetoothL2CAPChannel **)newChannel
                        withPSM:(BluetoothL2CAPPSM)psm
              withConfiguration:(NSDictionary *)channelConfiguration
                       delegate:(id)channelDelegate;

// :271  deprecated in 10.5
- (IOReturn)openL2CAPChannel:(BluetoothL2CAPPSM)psm
                findExisting:(BOOL)findExisting
                  newChannel:(IOBluetoothL2CAPChannel **)newChannel
    DEPRECATED_IN_MAC_OS_X_VERSION_10_5_AND_LATER;
```

`newChannel` "will only be set if kIOReturnSuccess is returned"
(:209-210, :236-237, :918-919, :948-949).

### Delegate protocol (IOBluetoothL2CAPChannel.h:367-376)

```objc
@protocol IOBluetoothL2CAPChannelDelegate
@optional
- (void)l2capChannelData:(IOBluetoothL2CAPChannel*)l2capChannel data:(void *)dataPointer length:(size_t)dataLength;        // :370
- (void)l2capChannelOpenComplete:(IOBluetoothL2CAPChannel*)l2capChannel status:(IOReturn)error;                           // :371
- (void)l2capChannelClosed:(IOBluetoothL2CAPChannel*)l2capChannel;                                                       // :372
- (void)l2capChannelReconfigured:(IOBluetoothL2CAPChannel*)l2capChannel;                                                 // :373
- (void)l2capChannelWriteComplete:(IOBluetoothL2CAPChannel*)l2capChannel refcon:(void*)refcon status:(IOReturn)error;     // :374
- (void)l2capChannelQueueSpaceAvailable:(IOBluetoothL2CAPChannel*)l2capChannel;                                          // :375
@end
```

All are `@optional`. **Type encodings are not documented**: the headers give
only Objective-C declarations, no `@encode` strings or C function-pointer
signatures for these selectors.

Delegate registration:

```objc
- (IOReturn)setDelegate:(id)channelDelegate;                                     // L2CAPChannel.h:261
- (IOReturn)setDelegate:(id)channelDelegate withConfiguration:(NSDictionary*)channelConfiguration;  // :281
```

> "A newly opened L2CAP channel will not complete its configuration process
> until the client that opened it registers a connectionHandler."
> (IOBluetoothL2CAPChannel.h:252-254)

The channel "will retain the delegate" (IOBluetoothL2CAPChannel.h:257).

---

## 3. Documented notes on SDP caching, connection lifetime, close ordering

### SDP caching

- The headers contain no statement about an SDP cache, its lifetime, expiry, or
  how to clear it. **Not documented.**
- `services` is populated only after a query has run, and the docs point to
  `getLastServicesUpdate` to judge freshness (IOBluetoothDevice.h:764-767).
- The system, not the individual client, performs the full service query
  (IOBluetoothDevice.h:769-770).
- `getServiceRecordForUUID:` will not start a query (IOBluetoothDevice.h:791-792).

### Connection lifetime

- `closeConnection` is synchronous and closes the baseband connection
  (IOBluetoothDevice.h:626-628).

### Close ordering (IOBluetoothL2CAPChannel.h)

> "Once a client is done with an IOBluetoothL2CAPChannel that it opened, it
> should call -closeChannel. Additionally, if the client does not intend to use
> the connection to the remote device any further, it should call -closeConnection
> on the IOBluetoothDevice object." (lines 68-71)

```objc
- (IOReturn)closeChannel;   // :161
```

> "This method may only be called by the client that opened the channel in the
> first place. In the future asynchronous and synchronous versions will be
> provided that let the client know when the close process has been finished."
> (:155-157)

So `closeChannel` initiates the close, but the header documents **no** return
value or callback that reports close completion (the `l2capChannelClosed:`
delegate method at :372 is the only documented close event).
`registerForChannelCloseNotification:selector:` (:360) also registers an
observer for channel close.

### Ownership

The sync and `withConfiguration` variants state "The L2CAP channel object is
already retained when this function returns success; the channel must be
released when the caller is done with it." (:913-914, :943-944, :929-930,
:959-960). The plain async variant at :249 does not include that sentence;
its documented result is only "kIOReturnSuccess if the open process was
successfully started (or if an existing L2CAP channel was found)."
(:245-246).

---

## Implications for kcd

- There is no documented public API to invalidate the SDP cache. The only
  documented refresh is issuing another `performSDPQuery:`; whether it returns
  cached data is not documented either way, so the stale-cache question cannot
  be settled from the headers alone (E1 logging remains the discriminator).
- `closeConnection` is documented only as baseband teardown, synchronous. The
  headers give no basis for expecting it to clear SDP records; any such effect
  would be unverified behaviour, not a documented contract.
- Own-SDP-over-L2CAP (PSM 1) would use the documented
  `openL2CAPChannelAsync:withPSM:delegate:` together with
  `l2capChannelOpenComplete:status:`, `l2capChannelData:data:length:` and
  `l2capChannelClosed:`; registering the delegate is documented as a
  prerequisite for the channel finishing configuration.
- Channel teardown order is documented: `closeChannel` first, then
  `closeConnection` if the device connection is no longer needed. Close
  completion is only observable through `l2capChannelClosed:`; `closeChannel`
  itself has no documented completion result.
