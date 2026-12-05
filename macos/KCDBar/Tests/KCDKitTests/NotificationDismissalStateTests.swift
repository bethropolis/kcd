import Testing
@testable import KCDKit

struct NotificationDismissalStateTests {
    @Test func repeatedCloseDoesNotStartTwoRequests() {
        var state = KCDNotificationDismissalState()
        let beganFirst = state.begin("n1")
        #expect(beganFirst)
        #expect(state.contains("n1"))
        let beganAgain = state.begin("n1")
        #expect(!beganAgain)
        #expect(state.ids == Set(["n1"]))
    }

    @Test func failedDismissReleasesTheCard() {
        var state = KCDNotificationDismissalState()
        let beganFirst = state.begin("n1")
        #expect(beganFirst)
        state.fail("n1")
        #expect(!state.contains("n1"))
        let beganAfterFailure = state.begin("n1")
        #expect(beganAfterFailure)
    }

    @Test func successfulDismissStaysTrackedUntilRemoval() {
        var state = KCDNotificationDismissalState()
        let beganFirst = state.begin("n1")
        let beganSecond = state.begin("n2")
        #expect(beganFirst)
        #expect(beganSecond)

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
