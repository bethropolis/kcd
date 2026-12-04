import Foundation

/// Pure carousel selection rules, kept out of the view so ordering, wrapping,
/// and fallback behavior can be tested without a window server.
public enum KCDMediaSelection {
    /// Returns the remembered device when it is still eligible, otherwise the
    /// first eligible device in display order.
    public static func resolvedDeviceID(selectedID: String?, choices: [String]) -> String? {
        if let selectedID, choices.contains(selectedID) { return selectedID }
        return choices.first
    }

    /// Returns the next device in wraparound order. A nil current selection
    /// resolves to the first device; a single choice returns itself.
    public static func nextDeviceID(selectedID: String?, choices: [String], direction: Int) -> String? {
        guard !choices.isEmpty else { return nil }
        let current = resolvedDeviceID(selectedID: selectedID, choices: choices)
        guard choices.count > 1, direction % choices.count != 0,
              let current, let index = choices.firstIndex(of: current) else {
            return current
        }
        let offset = direction % choices.count
        return choices[(index + offset + choices.count) % choices.count]
    }
}
