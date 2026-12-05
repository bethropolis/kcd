import Foundation
import Testing
@testable import KCDKit

struct NotificationAttachmentPolicyTests {
    @Test func acceptsBoundedRegularImage() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("kcd-attachment-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let file = dir.appendingPathComponent("icon.png")
        try Data([0x89, 0x50, 0x4E, 0x47]).write(to: file)

        let url = KCDNotificationAttachmentPolicy.sourceImageURL(file.path)
        #expect(url == file)
    }

    @Test func rejectsMissingEmptyAndOversizedFiles() throws {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("kcd-attachment-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }

        #expect(KCDNotificationAttachmentPolicy.sourceImageURL("") == nil)
        #expect(KCDNotificationAttachmentPolicy.sourceImageURL(dir.appendingPathComponent("missing.png").path) == nil)

        let empty = dir.appendingPathComponent("empty.png")
        FileManager.default.createFile(atPath: empty.path, contents: Data())
        #expect(KCDNotificationAttachmentPolicy.sourceImageURL(empty.path) == nil)

        let oversized = dir.appendingPathComponent("large.png")
        try Data(repeating: 0, count: KCDNotificationAttachmentPolicy.maxBytes + 1).write(to: oversized)
        #expect(KCDNotificationAttachmentPolicy.sourceImageURL(oversized.path) == nil)
    }
}
