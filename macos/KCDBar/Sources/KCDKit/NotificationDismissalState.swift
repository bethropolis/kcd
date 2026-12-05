import Foundation

/// Tracks panel cards with an in-flight dismiss request. A card stays marked
/// until the authoritative notification list removes it, so the close control
/// does not reappear between IPC acceptance and the cancellation event.
public struct KCDNotificationDismissalState: Equatable, Sendable {
    public private(set) var ids: Set<String> = []

    public init() {}

    /// Returns false when the card is already dismissing, preventing duplicate
    /// requests from a repeated click.
    public mutating func begin(_ id: String) -> Bool {
        guard !ids.contains(id) else { return false }
        ids.insert(id)
        return true
    }

    /// A failed request leaves the card present and usable.
    public mutating func fail(_ id: String) {
        ids.remove(id)
    }

    /// Drop tracked IDs that no longer exist; a successful dismiss is complete
    /// only once the authoritative list removes the notification.
    public mutating func retain(only present: Set<String>) {
        ids.formIntersection(present)
    }

    public func contains(_ id: String) -> Bool {
        ids.contains(id)
    }
}
