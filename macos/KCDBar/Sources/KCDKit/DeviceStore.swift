import Foundation
import Observation

public struct DeviceStoreState: Sendable, Equatable {
    public var devices: [String: KCDDeviceSummary] = [:]
    public var transfers: [KCDFileTransfer] = []
    public var notifications: [KCDRemoteNotification] = []
    public var daemonConnected = false
    public var capabilities: KCDHelloResponse?

    public init() {}
}

public struct KCDMenuBarPresentation: Sendable, Equatable {
    public let symbolName: String
    public let opacity: Double
    public let batteryText: String?
    public let isPlaying: Bool

    public init(symbolName: String, opacity: Double = 1, batteryText: String? = nil, isPlaying: Bool = false) {
        self.symbolName = symbolName
        self.opacity = opacity
        self.batteryText = batteryText
        self.isPlaying = isPlaying
    }
}

public enum DeviceStoreReducer {
    public static func orderedPairedDevices(in devices: [KCDDeviceSummary]) -> [KCDDeviceSummary] {
        devices.filter { $0.state == "PAIRED" }.sorted { left, right in
            if left.connected != right.connected { return left.connected }
            if left.connected, let leftSince = left.connectedSince, let rightSince = right.connectedSince,
               leftSince != rightSince { return leftSince < rightSince }
            if left.connected, left.connectedSince != nil, right.connectedSince == nil { return true }
            if left.connected, left.connectedSince == nil, right.connectedSince != nil { return false }
            let order = left.name.localizedCaseInsensitiveCompare(right.name)
            return order == .orderedSame ? left.id < right.id : order == .orderedAscending
        }
    }

    public static func firstConnectedDevice(in devices: [KCDDeviceSummary]) -> KCDDeviceSummary? {
        orderedPairedDevices(in: devices).first(where: \.connected)
    }

    /// A session is worth showing when it has real track metadata and is
    /// playing, or is a non-playing session the peer can resume. The KDE
    /// Connect schema does not define `playbackStatus`, so pause detection must
    /// not depend on that extension. An explicit empty update or player-list
    /// prune remains the session-close signal.
    public static func isEligibleMedia(_ media: KCDMediaState) -> Bool {
        guard !media.player.isEmpty,
              !media.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return false
        }
        if media.isPlaying { return true }
        return media.canPlay || media.canControl
    }

    public static func mediaChoices(in devices: [KCDDeviceSummary]) -> [(device: KCDDeviceSummary, media: KCDMediaState)] {
        orderedPairedDevices(in: devices).compactMap { device in
            guard device.connected, let media = device.media, isEligibleMedia(media) else { return nil }
            return (device: device, media: media)
        }
    }

    public static func topMedia(in devices: [KCDDeviceSummary]) -> (device: KCDDeviceSummary, media: KCDMediaState)? {
        guard let device = firstConnectedDevice(in: devices), let media = device.media,
              isEligibleMedia(media) else {
            return nil
        }
        return (device, media)
    }

    public static func primaryPairedDevice(in devices: [KCDDeviceSummary]) -> KCDDeviceSummary? {
        return orderedPairedDevices(in: devices).first
    }

    public static func reduceMediaWatch(_ state: DeviceStoreState, item: KCDWatchItem) -> DeviceStoreState {
        guard case .event(let event) = item else { return state }
        if event.knownType == .stateSnapshot,
           let snapshot = try? event.decodePayload(KCDSnapshot.self) {
            var state = state
            for summary in snapshot.devices {
                if var device = state.devices[summary.id] {
                    device.media = summary.media
                    state.devices[summary.id] = device
                } else {
                    state.devices[summary.id] = summary
                }
            }
            return state
        }
        return reduce(state, item: item)
    }

    public static func reduce(_ state: DeviceStoreState, item: KCDWatchItem) -> DeviceStoreState {
        var state = state
        switch item {
        case .connection(.connected):
            state.daemonConnected = true
        case .connection(.reconnecting):
            state.daemonConnected = false
        case .capabilities(let capabilities):
            state.capabilities = capabilities
        case .event(let event):
            apply(event, to: &state)
        }
        return state
    }

    private static func apply(_ event: KCDIPCEvent, to state: inout DeviceStoreState) {
        switch event.knownType {
        case .stateSnapshot:
            guard let snapshot = try? event.decodePayload(KCDSnapshot.self) else { return }
            state.devices = Dictionary(snapshot.devices.map { ($0.id, $0) }, uniquingKeysWith: { _, latest in latest })
        case .deviceAdded:
            guard let device = try? event.decodePayload(KCDDeviceSummary.self) else { return }
            state.devices[device.id] = device
        case .deviceRemoved:
            if let id = event.deviceId { state.devices.removeValue(forKey: id) }
        case .deviceConnected:
            updateDevice(event, in: &state) { device in
                device.connected = true
                device.lastSeen = event.timestamp ?? device.lastSeen
                if let connectedSince = (try? event.decodePayload(ConnectedEventPayload.self))?.connectedSince {
                    device.connectedSince = connectedSince
                }
            }
        case .deviceDisconnected:
            updateDevice(event, in: &state) {
                $0.connected = false
                $0.connectedSince = nil
                // A disconnected device has no live daemon SFTP session. Do not
                // keep showing Unmount until an unmounted event or reconnect
                // snapshot proves the current state.
                $0.sftp = nil
            }
        case .batteryUpdate:
            guard let id = event.deviceId,
                  let payload = try? event.decodePayload(LiveBatteryPayload.self),
                  var device = state.devices[id] else { return }
            device.battery = KCDBatteryStatus(charge: payload.charge, charging: payload.charging, batteryAgeMs: 0)
            state.devices[id] = device
        case .shareProgress:
            guard let id = event.deviceId,
                  let payload = try? event.decodePayload(ShareProgressPayload.self),
                  let file = payload.file else { return }
            var transfer = transfer(file: file, deviceID: id, in: state) ?? KCDFileTransfer(deviceID: id, file: file)
            transfer.current = payload.current ?? transfer.current
            transfer.total = payload.total ?? transfer.total
            state.transfers.removeAll { $0.id == transfer.id }
            state.transfers.append(transfer)
        case .shareComplete:
            guard let id = event.deviceId,
                  let payload = try? event.decodePayload(ShareCompletePayload.self),
                  let file = payload.file else { return }
            var transfer = transfer(file: file, deviceID: id, in: state) ?? KCDFileTransfer(deviceID: id, file: file)
            transfer.success = payload.success
            transfer.error = payload.error
            if payload.success == true { transfer.current = transfer.total }
            state.transfers.removeAll { $0.id == transfer.id }
            state.transfers.append(transfer)
        case .mprisUpdate:
            guard let id = event.deviceId,
                  let media = try? event.decodePayload(KCDMediaState.self),
                  var device = state.devices[id] else { return }
            if media.player.isEmpty && media.title.isEmpty {
                device.media = nil
            } else {
                device.media = media
            }
            state.devices[id] = device
        case .notification:
            guard let id = event.deviceId,
                  let payload = try? event.decodePayload(KCDNotificationPayload.self),
                  !payload.id.isEmpty else { return }
            // Android may re-post an existing notification without repeating
            // its icon payload. Keep the icon already resolved for this stable
            // notification identity instead of dropping back to a monogram.
            let existing = state.notifications.first {
                $0.deviceID == id && $0.notificationID == payload.id
            }
            let notification = KCDRemoteNotification(
                deviceID: id, notificationID: payload.id, appName: payload.appName, title: payload.title,
                text: payload.text, ticker: payload.ticker, groupName: payload.groupName,
                actions: payload.actions, conversation: payload.conversation, silent: payload.silent,
                requestReplyId: payload.requestReplyId,
                receivedAt: KCDEventTimestamp.date(from: event.timestamp),
                payloadHash: payload.payloadHash ?? existing?.payloadHash,
                appIconPath: payload.iconPath ?? existing?.appIconPath
            )
            if payload.iconUpdate {
                // Icon follow-ups update the visual asset only. Ignore them for
                // a notification that was already canceled.
                guard let index = state.notifications.firstIndex(where: { $0.id == notification.id }) else {
                    NSLog("KCDBar: icon update for an unknown notification")
                    return
                }
                // Keep the original receive time and list position so a late
                // icon does not reorder the card or reset its age.
                let existing = state.notifications[index]
                state.notifications[index] = KCDRemoteNotification(
                    deviceID: existing.deviceID, notificationID: existing.notificationID,
                    appName: existing.appName, title: existing.title, text: existing.text,
                    ticker: existing.ticker, groupName: existing.groupName,
                    actions: existing.actions, conversation: existing.conversation,
                    silent: existing.silent, requestReplyId: existing.requestReplyId,
                    receivedAt: existing.receivedAt,
                    payloadHash: payload.payloadHash ?? existing.payloadHash,
                    appIconPath: payload.iconPath ?? existing.appIconPath
                )
                NSLog("KCDBar: notification icon update applied")
                return
            }
            state.notifications.removeAll { $0.id == notification.id }
            state.notifications.append(notification)
        case .notificationCanceled:
            guard let id = event.deviceId,
                  let payload = try? event.decodePayload(NotificationCanceledPayload.self) else { return }
            state.notifications.removeAll { $0.deviceID == id && $0.notificationID == payload.id }
        case .sftpMounted:
            updateDevice(event, in: &state) { device in
                let mountPoint = (try? event.decodePayload(SftpMountEvent.self))?.mountPoint
                device.sftp = KCDSftpMountState(mounted: true, mountPoint: mountPoint)
            }
        case .sftpUnmounted:
            updateDevice(event, in: &state) { $0.sftp = nil }
        case .pairRequested:
            updateDevice(event, in: &state) { device in
                device.state = requestDirection(event) == "outgoing" ? "PAIR_REQUESTED" : "PAIR_REQUESTED_BY_PEER"
                device.connected = true
                device.lastSeen = event.timestamp ?? device.lastSeen
                if let payload = try? event.decodePayload(PairEventPayload.self) {
                    device.name = payload.name ?? device.name
                    device.type = payload.type ?? device.type
                    device.verificationKey = payload.verificationKey
                }
            }
        case .pairAccepted:
            updateDevice(event, in: &state) { $0.state = "PAIRED" }
        case .pairRejected:
            updateDevice(event, in: &state) { $0.state = "UNPAIRED" }
        default:
            break
        }
    }

    private static func transfer(file: String, deviceID: String, in state: DeviceStoreState) -> KCDFileTransfer? {
        state.transfers.first { $0.deviceID == deviceID && $0.file == file }
    }

    private static func updateDevice(_ event: KCDIPCEvent, in state: inout DeviceStoreState,
                                    update: (inout KCDDeviceSummary) -> Void) {
        guard let id = event.deviceId else { return }
        if var device = state.devices[id] {
            update(&device)
            state.devices[id] = device
        } else if event.knownType == .deviceConnected || event.knownType == .pairRequested {
            let payload = try? event.decodePayload(PairEventPayload.self)
            var device = KCDDeviceSummary(
                id: id,
                name: payload?.name ?? id,
                type: payload?.type ?? "phone",
                state: event.knownType == .pairRequested && payload?.direction == "outgoing" ? "PAIR_REQUESTED" :
                    (event.knownType == .pairRequested ? "PAIR_REQUESTED_BY_PEER" : "PAIRED"),
                connected: true,
                lastSeen: event.timestamp,
                battery: nil,
                media: nil,
                verificationKey: payload?.verificationKey
            )
            update(&device)
            state.devices[id] = device
        }
    }

    private static func requestDirection(_ event: KCDIPCEvent) -> String? {
        (try? event.decodePayload(PairEventPayload.self))?.direction
    }

    public static func presentation(for state: DeviceStoreState) -> KCDMenuBarPresentation {
        guard state.daemonConnected else {
            return KCDMenuBarPresentation(symbolName: "iphone.slash", opacity: 0.45)
        }

        let devices = state.devices.values.sorted {
            let order = $0.name.localizedCaseInsensitiveCompare($1.name)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
        // A phone can re-send a pair request while reconnecting, and a pending
        // request from another device must not hide the fact that a paired
        // phone is already connected. Surface discovery only when no paired
        // device is live; the panel still shows the pending request.
        if let paired = firstConnectedDevice(in: Array(state.devices.values)) {
            let batteryText = paired.battery.map { String(format: "%3d%%", $0.charge) }
            let isPlaying = topMedia(in: Array(state.devices.values))?.media.isPlaying == true
            return KCDMenuBarPresentation(symbolName: "iphone", batteryText: batteryText, isPlaying: isPlaying)
        }
        if devices.contains(where: { $0.state == "PAIR_REQUESTED" || $0.state == "PAIR_REQUESTED_BY_PEER" }) {
            return KCDMenuBarPresentation(symbolName: "iphone.radiowaves.left.and.right")
        }
        return KCDMenuBarPresentation(symbolName: "iphone.slash")
    }

    public static func pairingStarted(_ state: DeviceStoreState, deviceID: String, verificationKey: String?) -> DeviceStoreState {
        var state = state
        guard var device = state.devices[deviceID] else { return state }
        device.state = "PAIR_REQUESTED"
        device.verificationKey = verificationKey
        state.devices[deviceID] = device
        return state
    }

    public static func pairingAccepted(_ state: DeviceStoreState, deviceID: String) -> DeviceStoreState {
        var state = state
        guard var device = state.devices[deviceID] else { return state }
        device.state = "PAIRED"
        device.verificationKey = nil
        state.devices[deviceID] = device
        return state
    }

    public static func pairingRefused(_ state: DeviceStoreState, deviceID: String) -> DeviceStoreState {
        var state = state
        guard var device = state.devices[deviceID] else { return state }
        device.state = "UNPAIRED"
        device.verificationKey = nil
        state.devices[deviceID] = device
        return state
    }

    public static func transferStarted(_ state: DeviceStoreState, transfer: KCDFileTransfer) -> DeviceStoreState {
        var state = state
        state.transfers.removeAll { $0.id == transfer.id }
        state.transfers.append(transfer)
        return state
    }

    public static func transferFailed(_ state: DeviceStoreState, transferID: String, error: String) -> DeviceStoreState {
        var state = state
        guard let index = state.transfers.firstIndex(where: { $0.id == transferID }) else { return state }
        state.transfers[index].success = false
        state.transfers[index].error = error
        return state
    }
}

public enum KCDInstallationState: Sendable, Equatable {
    case ready
    case notInstalled
    case binaryMissing
    case launchAgentMissing
}

public enum KCDPanelState: Sendable, Equatable {
    case notInstalled
    case binaryMissing
    case launchAgentMissing
    case daemonStopped
    case incompatibleDaemon(version: Int)
    case noPairedDevice([KCDDeviceSummary])
    case waitingForPhone(KCDDeviceSummary)
    case phoneRequestedPairing(KCDDeviceSummary)
    case pairedOffline(KCDDeviceSummary)
    case connected(KCDDeviceSummary)
}

public enum KCDPanelStateResolver {
    public static func resolve(state: DeviceStoreState, installation: KCDInstallationState) -> KCDPanelState {
        guard state.daemonConnected else {
            switch installation {
            case .ready: return .daemonStopped
            case .notInstalled: return .notInstalled
            case .binaryMissing: return .binaryMissing
            case .launchAgentMissing: return .launchAgentMissing
            }
        }
        if let version = state.capabilities?.apiVersion, version < IPCClient.apiVersion {
            return .incompatibleDaemon(version: version)
        }

        let devices = state.devices.values.sorted {
            let order = $0.name.localizedCaseInsensitiveCompare($1.name)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
        if let incoming = devices.first(where: { $0.state == "PAIR_REQUESTED_BY_PEER" }) {
            return .phoneRequestedPairing(incoming)
        }
        if let outgoing = devices.first(where: { $0.state == "PAIR_REQUESTED" }) {
            return .waitingForPhone(outgoing)
        }
        if let paired = DeviceStoreReducer.primaryPairedDevice(in: Array(devices)) {
            return paired.connected ? .connected(paired) : .pairedOffline(paired)
        }
        return .noPairedDevice(devices.filter { $0.state == "UNPAIRED" || $0.state == "UNKNOWN" })
    }

}

@MainActor
@Observable
public final class DeviceStore {
    public private(set) var state = DeviceStoreState()
    /// True once the main watch has applied a full-state snapshot. A pairing
    /// notification action that launched the app waits for this before judging
    /// whether its request is still current.
    public private(set) var hasReceivedSnapshot = false
    private var watchTask: Task<Void, Never>?
    private var mainWatchIncludesMedia = false
    private var mediaWatchTask: Task<Void, Never>?
    public private(set) var mediaWatchActive = false
    var onShareEvent: ((KCDIPCEvent) -> Void)?
    var onNotificationEvent: ((KCDIPCEvent) -> Void)?
    /// Called on the main actor after every state commit. Views that derive
    /// from the store (the menu-bar status item) install this instead of
    /// relying on a one-shot Observation tracking pass, which can miss or
    /// re-arm late during reconnect bursts.
    public var onStateChange: (() -> Void)?

    public init() {}

    public var presentation: KCDMenuBarPresentation {
        DeviceStoreReducer.presentation(for: state)
    }

    public func apply(_ item: KCDWatchItem) {
        setState(DeviceStoreReducer.reduce(state, item: item))
        if case .event(let event) = item, event.knownType == .stateSnapshot {
            hasReceivedSnapshot = true
        }
        if case .event(let event) = item,
           event.knownType == .shareProgress || event.knownType == .shareComplete {
            onShareEvent?(event)
        }
        if case .event(let event) = item,
           event.knownType == .notification || event.knownType == .notificationCanceled {
            onNotificationEvent?(event)
        }
    }

    public func transferStarted(_ transfer: KCDFileTransfer) {
        setState(DeviceStoreReducer.transferStarted(state, transfer: transfer))
    }

    public func transferFailed(id: String, error: String) {
        setState(DeviceStoreReducer.transferFailed(state, transferID: id, error: error))
    }

    public func setShareEventHandler(_ handler: @escaping (KCDIPCEvent) -> Void) {
        onShareEvent = handler
    }

    public func setNotificationEventHandler(_ handler: @escaping (KCDIPCEvent) -> Void) {
        onNotificationEvent = handler
    }

    public func pairingStarted(deviceID: String, verificationKey: String?) {
        setState(DeviceStoreReducer.pairingStarted(state, deviceID: deviceID, verificationKey: verificationKey))
    }

    public func pairingAccepted(deviceID: String) {
        setState(DeviceStoreReducer.pairingAccepted(state, deviceID: deviceID))
    }

    public func pairingRefused(deviceID: String) {
        setState(DeviceStoreReducer.pairingRefused(state, deviceID: deviceID))
    }

    public func start(client: IPCClient, includeMediaEvents: Bool = false) {
        guard watchTask == nil else { return }
        mainWatchIncludesMedia = includeMediaEvents
        watchTask = Task { [weak self] in
            let events = includeMediaEvents ? KCDIPCEventType.menuBarEventsWithMedia : KCDIPCEventType.menuBarEvents
            let stream = await client.watch(events: events)
            for await item in stream {
                guard !Task.isCancelled else { break }
                self?.apply(item)
            }
        }
    }

    public func stop() {
        watchTask?.cancel()
        watchTask = nil
        stopMediaWatch()
    }

    private func setState(_ newState: DeviceStoreState) {
        state = newState
        onStateChange?()
    }

    public func restart(client: IPCClient, includeMediaEvents: Bool = false) {
        stop()
        hasReceivedSnapshot = false
        setState(DeviceStoreState())
        start(client: client, includeMediaEvents: includeMediaEvents)
    }

    public func restartMainWatch(client: IPCClient, includeMediaEvents: Bool) {
        guard mainWatchIncludesMedia != includeMediaEvents else { return }
        watchTask?.cancel()
        watchTask = nil
        start(client: client, includeMediaEvents: includeMediaEvents)
    }

    public func startMediaWatch(client: IPCClient) {
        guard mediaWatchTask == nil else { return }
        mediaWatchActive = true
        mediaWatchTask = Task { [weak self] in
            let stream = await client.watch(events: [KCDIPCEventType.mprisUpdate.rawValue], handles: [])
            for await item in stream {
                guard !Task.isCancelled else { break }
                guard let self else { break }
                self.setState(DeviceStoreReducer.reduceMediaWatch(self.state, item: item))
            }
        }
    }

    public func stopMediaWatch() {
        mediaWatchTask?.cancel()
        mediaWatchTask = nil
        mediaWatchActive = false
    }
}

private struct LiveBatteryPayload: Decodable {
    let charge: Int
    let charging: Bool
}

private struct PairEventPayload: Decodable {
    let name: String?
    let type: String?
    let verificationKey: String?
    let direction: String?
}

private struct ConnectedEventPayload: Decodable {
    let connectedSince: Int64?
}

private struct ShareProgressPayload: Decodable {
    let file: String?
    let current: Int64?
    let total: Int64?
}

private struct ShareCompletePayload: Decodable {
    let file: String?
    let success: Bool?
    let error: String?
}

private struct NotificationCanceledPayload: Decodable {
    let id: String
}

private struct SftpMountEvent: Decodable {
    let mountPoint: String?
}
