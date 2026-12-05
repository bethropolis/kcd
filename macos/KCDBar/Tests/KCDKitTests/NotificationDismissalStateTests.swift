import Testing
@testable import KCDKit

struct NotificationDismissalStateTests {
    @Test func repeatedCloseDoesNotStartTwoRequests() {
        var state = KCDNotificationDismissalState()
        #expect(state.begin("n1"))
        #expect(state.contains("n1"))
        #expect(!state.begin("n1"))
        #expect(state.ids == Set(["n1"]))
    }

    @Test func failedDismissReleasesTheCard() {
        var state = KCDNotificationDismissalState()
        #expect(state.begin("n1"))
        state.fail("n1")
        #expect(!state.contains("n1"))
        #expect(state.begin("n1"))
    }

    @Test func successfulDismissStaysTrackedUntilRemoval() {
        var state = KCDNotificationDismissalState()
        #expect(state.begin("n1"))
        #expect(state.begin("n2"))

        // IPC acceptance alone must not make the X reappear: the card is
        // still in the list, so the in-flight mark remains.
        state.retain(only: ["n1", "n2"])
        #expect(state.contains("n1"))

        // The authoritative list removal clears the mark.
        state.retain(only: ["n2"])
        #expect(!state.contains("n1"))
        #expect(state.contains("n2"))
    }
}
