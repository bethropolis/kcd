import Foundation
import Testing
@testable import KCDKit

struct NotificationReplyTests {
    @Test func draftIsTrimmedOnlyWhenSent() {
        var model = KCDNotificationReplyModel()
        model.setDraft("  hello  ", for: "n1")
        #expect(model.draft(for: "n1") == "  hello  ")
        #expect(model.canSend(for: "n1", requestReplyID: "r1"))

        #expect(model.beginSend(for: "n1", requestReplyID: "r1") == "hello")
        #expect(model.phase(for: "n1") == .sending)
        #expect(!model.canSend(for: "n1", requestReplyID: "r1"))
    }

    @Test func emptyAndUnsupportedRepliesCannotSend() {
        var model = KCDNotificationReplyModel()
        #expect(!model.canSend(for: "n1", requestReplyID: "r1"))
        model.setDraft("   \n", for: "n1")
        #expect(!model.canSend(for: "n1", requestReplyID: "r1"))
        model.setDraft("hello", for: "n1")
        #expect(!model.canSend(for: "n1", requestReplyID: nil))
        #expect(model.beginSend(for: "n1", requestReplyID: nil) == nil)
    }

    @Test func duplicateSendWhileInFlightIsRejected() {
        var model = KCDNotificationReplyModel()
        model.setDraft("hello", for: "n1")
        #expect(model.beginSend(for: "n1", requestReplyID: "r1") == "hello")
        #expect(model.beginSend(for: "n1", requestReplyID: "r1") == nil)
        #expect(model.phase(for: "n1") == .sending)
    }

    @Test func successClearsDraftAndFailureKeepsIt() {
        var model = KCDNotificationReplyModel()
        model.setDraft("hello", for: "n1")
        _ = model.beginSend(for: "n1", requestReplyID: "r1")
        model.fail(for: "n1", error: "daemon unavailable")
        #expect(model.phase(for: "n1") == .failed("daemon unavailable"))
        #expect(model.draft(for: "n1") == "hello")
        #expect(model.canSend(for: "n1", requestReplyID: "r1"))

        model.setDraft("hello again", for: "n1")
        #expect(model.phase(for: "n1") == .idle)
        _ = model.beginSend(for: "n1", requestReplyID: "r1")
        model.succeed(for: "n1")
        #expect(model.phase(for: "n1") == .sent)
        #expect(model.draft(for: "n1").isEmpty)
    }

    @Test func pruneDropsCanceledNotifications() {
        var model = KCDNotificationReplyModel()
        model.setDraft("one", for: "n1")
        model.setDraft("two", for: "n2")
        model.prune(keeping: ["n2"])
        #expect(model.draft(for: "n1").isEmpty)
        #expect(model.draft(for: "n2") == "two")
        model.remove("n2")
        #expect(model.draft(for: "n2").isEmpty)
    }

    @Test func eventTimestampUsesFractionalOrPlainRFC3339AndFallsBack() {
        let fractional = KCDEventTimestamp.date(from: "2026-12-04T20:15:30.123Z")
        #expect(fractional.timeIntervalSince1970 > 0)
        let plain = KCDEventTimestamp.date(from: "2026-12-04T20:15:30Z")
        #expect(plain.timeIntervalSince1970 > 0)
        let fallback = Date(timeIntervalSince1970: 42)
        #expect(KCDEventTimestamp.date(from: nil, now: fallback) == fallback)
        #expect(KCDEventTimestamp.date(from: "not a date", now: fallback) == fallback)
    }
}
