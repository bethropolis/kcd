import Foundation

/// Pure notification-card presentation rules. Kept in KCDKit so icon identity,
/// text de-duplication, and action overflow can be tested without AppKit.
public enum KCDNotificationPresentation {
    public struct Message: Equatable, Sendable {
        public let header: String
        public let sender: String?
        public let title: String?
        public let body: String

        public init(header: String, sender: String?, title: String?, body: String) {
            self.header = header
            self.sender = sender
            self.title = title
            self.body = body
        }
    }

    public static func splitActions(_ actions: [String], inlineLimit: Int = 2) -> (inline: [String], overflow: [String]) {
        guard inlineLimit > 0 else { return ([], actions) }
        let inline = Array(actions.prefix(inlineLimit))
        return (inline, Array(actions.dropFirst(inline.count)))
    }

    /// A stable cache key. Only a validated 32-character hex payload hash is
    /// used; otherwise a non-empty daemon-provided path is the fallback. A
    /// changed hash therefore selects a new cache entry.
    public static func iconCacheKey(payloadHash: String?, iconPath: String?) -> String? {
        if let hash = payloadHash?.trimmingCharacters(in: .whitespacesAndNewlines),
           isHexHash(hash) {
            return "hash:\(hash.lowercased())"
        }
        if let path = iconPath?.trimmingCharacters(in: .whitespacesAndNewlines), !path.isEmpty {
            return "path:\(path)"
        }
        return nil
    }

    public static func monogram(appName: String) -> String {
        guard let character = appName.first(where: { $0.isLetter || $0.isNumber }) else {
            return "?"
        }
        return String(character).uppercased()
    }

    public static func message(appName: String, title: String, text: String, ticker: String?,
                               conversation: [KCDNotificationMessage]) -> Message {
        let latest = conversation.last
        let header = firstNonEmpty(appName, title, "Notification")
        let rawSender = latest?.sender.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let rawTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        var body = firstNonEmpty(text, ticker ?? "", latest?.content ?? "")

        var sender: String? = rawSender.isEmpty ? nil : rawSender
        if let current = sender, current == header || current == rawTitle {
            sender = nil
        }
        if let current = sender, body == current {
            body = ""
        }

        var contextTitle: String? = rawTitle.isEmpty || rawTitle == header ? nil : rawTitle
        if let current = contextTitle {
            if current == body {
                contextTitle = nil
            } else if let sender, current == sender {
                contextTitle = nil
            }
        }

        return Message(header: header, sender: sender, title: contextTitle, body: body)
    }

    public static func isHexHash(_ value: String) -> Bool {
        guard value.count == 32 else { return false }
        return value.allSatisfy { $0.isHexDigit }
    }

    private static func firstNonEmpty(_ values: String...) -> String {
        for value in values {
            let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty { return trimmed }
        }
        return ""
    }
}
