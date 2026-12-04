import Foundation

public enum KCDNotificationReplyPhase: Sendable, Equatable {
    case idle
    case sending
    case sent
    case failed(String)

    public var isSending: Bool {
        if case .sending = self { return true }
        return false
    }

    public var isSent: Bool {
        if case .sent = self { return true }
        return false
    }

    public var error: String? {
        if case .failed(let message) = self { return message }
        return nil
    }
}

/// Per-notification reply drafts and send phases. Keeping this separate from
/// the view makes failure retention and duplicate-send guards testable.
public struct KCDNotificationReplyModel: Sendable, Equatable {
    private var drafts: [String: String] = [:]
    private var phases: [String: KCDNotificationReplyPhase] = [:]

    public init() {}

    public func draft(for id: String) -> String {
        drafts[id] ?? ""
    }

    public func phase(for id: String) -> KCDNotificationReplyPhase {
        phases[id] ?? .idle
    }

    public func canSend(for id: String, requestReplyID: String?) -> Bool {
        requestReplyID != nil &&
            !draft(for: id).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            !phase(for: id).isSending
    }

    /// Editing after a failure returns the card to its default state so the
    /// error does not stick while the user retries.
    public mutating func setDraft(_ value: String, for id: String) {
        drafts[id] = value
        if case .failed = phase(for: id) {
            phases[id] = .idle
        }
    }

    /// Returns the trimmed message and marks the send in flight, or nil when
    /// the reply is empty, unsupported, or already sending.
    public mutating func beginSend(for id: String, requestReplyID: String?) -> String? {
        guard canSend(for: id, requestReplyID: requestReplyID) else { return nil }
        phases[id] = .sending
        return draft(for: id).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public mutating func succeed(for id: String) {
        phases[id] = .sent
        drafts[id] = ""
    }

    /// Keeps the draft so the user can retry after an IPC failure.
    public mutating func fail(for id: String, error: String) {
        phases[id] = .failed(error)
    }

    public mutating func remove(_ id: String) {
        drafts.removeValue(forKey: id)
        phases.removeValue(forKey: id)
    }

    public mutating func prune(keeping ids: Set<String>) {
        for id in drafts.keys.filter({ !ids.contains($0) }) {
            drafts.removeValue(forKey: id)
        }
        for id in phases.keys.filter({ !ids.contains($0) }) {
            phases.removeValue(forKey: id)
        }
    }
}
