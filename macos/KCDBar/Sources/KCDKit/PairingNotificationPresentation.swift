import Foundation

/// One actionable incoming pairing request, independent of UserNotifications.
public struct KCDPairingNotification: Sendable, Equatable {
    public let deviceID: String
    public let deviceName: String
    public let verificationKey: String

    public init(deviceID: String, deviceName: String, verificationKey: String) {
        self.deviceID = deviceID
        self.deviceName = deviceName
        self.verificationKey = verificationKey
    }

    /// One stable identifier per device, so duplicate or updated requests
    /// replace the delivered notification instead of stacking.
    public var identifier: String { "kcd.pairing.\(deviceID)" }
    public var title: String { "Pairing request" }

    public var body: String {
        guard !verificationKey.isEmpty else {
            // Never invent digits when the event did not carry a code.
            return "Open KCDBar to compare the code before accepting."
        }
        return "Compare this code on both devices before accepting: \(verificationKey)"
    }
}

public enum KCDPairingNotificationPolicy {
    /// Incoming requests that are still connected and awaiting a decision.
    /// Outgoing requests, accepted/rejected devices, and offline devices are
    /// intentionally excluded.
    public static func pending(in state: DeviceStoreState) -> [KCDPairingNotification] {
        state.devices.values.compactMap { device in
            guard device.state == "PAIR_REQUESTED_BY_PEER", device.connected else { return nil }
            return KCDPairingNotification(
                deviceID: device.id,
                deviceName: device.name,
                verificationKey: device.verificationKey ?? ""
            )
        }.sorted { left, right in
            let order = left.deviceName.localizedCaseInsensitiveCompare(right.deviceName)
            return order == .orderedSame ? left.deviceID < right.deviceID : order == .orderedAscending
        }
    }

    /// A notification action is only valid for the request that is still
    /// pending in the store. A changed code must not accept a newer request.
    public static func isCurrent(_ notification: KCDPairingNotification, in state: DeviceStoreState) -> Bool {
        guard let device = state.devices[notification.deviceID],
              device.state == "PAIR_REQUESTED_BY_PEER",
              device.connected else {
            return false
        }
        return (device.verificationKey ?? "") == notification.verificationKey
    }
}

/// Native notification action identifiers; the controller maps these to the
/// existing PairingController accept/refuse paths.
public enum KCDPairingNotificationAction: String, Sendable, CaseIterable {
    case accept = "KCD_PAIR_ACCEPT"
    case deny = "KCD_PAIR_DENY"
}
