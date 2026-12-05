import Foundation

/// Validates the daemon-provided image before it is handed to
/// UserNotifications. The same bounds are used by the in-panel card.
public enum KCDNotificationAttachmentPolicy {
    public static let maxBytes = 1_048_576

    public static func sourceImageURL(_ path: String) -> URL? {
        guard !path.isEmpty else { return nil }
        let url = URL(fileURLWithPath: path)
        guard url.isFileURL,
              let values = try? url.resourceValues(forKeys: [.fileSizeKey, .isRegularFileKey]),
              values.isRegularFile == true,
              let size = values.fileSize,
              size > 0,
              size <= maxBytes else {
            return nil
        }
        return url
    }
}
