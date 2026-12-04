import Testing
@testable import KCDKit

struct NotificationPresentationTests {
    @Test func iconCacheKeyUsesValidHashThenPathAndHandlesChanges() {
        let hash = String(repeating: "A", count: 32)
        #expect(KCDNotificationPresentation.iconCacheKey(payloadHash: hash, iconPath: "/tmp/a.png") == "hash:\(hash.lowercased())")
        #expect(KCDNotificationPresentation.iconCacheKey(payloadHash: "not-a-hash", iconPath: "/tmp/a.png") == "path:/tmp/a.png")
        #expect(KCDNotificationPresentation.iconCacheKey(payloadHash: nil, iconPath: "/tmp/a.png") == "path:/tmp/a.png")
        #expect(KCDNotificationPresentation.iconCacheKey(payloadHash: nil, iconPath: "") == nil)
        #expect(KCDNotificationPresentation.iconCacheKey(payloadHash: String(repeating: "b", count: 32), iconPath: "/tmp/a.png")
            != KCDNotificationPresentation.iconCacheKey(payloadHash: String(repeating: "c", count: 32), iconPath: "/tmp/a.png"))
    }

    @Test func monogramUsesFirstRealCharacterAndFallback() {
        #expect(KCDNotificationPresentation.monogram(appName: "WhatsApp") == "W")
        #expect(KCDNotificationPresentation.monogram(appName: "  telegram") == "T")
        #expect(KCDNotificationPresentation.monogram(appName: "📱 Chat") == "C")
        #expect(KCDNotificationPresentation.monogram(appName: "📱") == "?")
    }

    @Test func actionOverflowPreservesExactOrder() {
        let actions = ["Mark as read", "Archive", "Delete", "Open"]
        let split = KCDNotificationPresentation.splitActions(actions, inlineLimit: 2)
        #expect(split.inline == ["Mark as read", "Archive"])
        #expect(split.overflow == ["Delete", "Open"])
        #expect(KCDNotificationPresentation.splitActions([], inlineLimit: 2).inline.isEmpty)
    }

    @Test func messagePartsDoNotDuplicateSenderTitleOrBody() {
        let duplicate = KCDNotificationPresentation.message(
            appName: "Chat", title: "Ada", text: "Hello",
            ticker: nil, conversation: [KCDNotificationMessage(sender: "Ada", content: "Hello")]
        )
        #expect(duplicate.header == "Chat")
        #expect(duplicate.sender == nil)
        #expect(duplicate.title == "Ada")
        #expect(duplicate.body == "Hello")

        let conversation = KCDNotificationPresentation.message(
            appName: "Chat", title: "", text: "", ticker: nil,
            conversation: [KCDNotificationMessage(sender: "Bob", content: "Hi")]
        )
        #expect(conversation.sender == "Bob")
        #expect(conversation.title == nil)
        #expect(conversation.body == "Hi")

        let titleOnly = KCDNotificationPresentation.message(
            appName: "Mail", title: "Inbox", text: "", ticker: nil, conversation: []
        )
        #expect(titleOnly.header == "Mail")
        #expect(titleOnly.title == "Inbox")
        #expect(titleOnly.body.isEmpty)
    }

    @Test func missingAppNameFallsBackToTitleWithoutDuplicatingIt() {
        let parts = KCDNotificationPresentation.message(
            appName: "", title: "A title", text: "Body", ticker: nil, conversation: []
        )
        #expect(parts.header == "A title")
        #expect(parts.title == nil)
        #expect(parts.body == "Body")
    }
}
