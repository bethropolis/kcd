import Testing
@testable import KCDKit

struct MediaSelectionTests {
    @Test func resolvedSelectionKeepsEligibleDeviceAndFallsBack() {
        #expect(KCDMediaSelection.resolvedDeviceID(selectedID: "b", choices: ["a", "b"]) == "b")
        #expect(KCDMediaSelection.resolvedDeviceID(selectedID: "gone", choices: ["a", "b"]) == "a")
        #expect(KCDMediaSelection.resolvedDeviceID(selectedID: "gone", choices: []) == nil)
    }

    @Test func selectionWrapsInBothDirections() {
        let choices = ["a", "b", "c"]
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "a", choices: choices, direction: 1) == "b")
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "c", choices: choices, direction: 1) == "a")
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "a", choices: choices, direction: -1) == "c")
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "b", choices: choices, direction: -1) == "a")
    }

    @Test func nilSelectionStartsAtFirstAndDirectionZeroDoesNotMove() {
        let choices = ["a", "b"]
        #expect(KCDMediaSelection.nextDeviceID(selectedID: nil, choices: choices, direction: 1) == "b")
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "b", choices: choices, direction: 0) == "b")
        #expect(KCDMediaSelection.nextDeviceID(selectedID: nil, choices: [], direction: 1) == nil)
    }

    @Test func newOrDisconnectedSessionKeepsDeterministicSelection() {
        // A second session appearing must not steal the current selection.
        #expect(KCDMediaSelection.resolvedDeviceID(selectedID: "a", choices: ["a", "b"]) == "a")
        // The selected device disappearing falls back to the first survivor.
        #expect(KCDMediaSelection.resolvedDeviceID(selectedID: "b", choices: ["a"]) == "a")
        // The sole remaining player pages to itself.
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "a", choices: ["a"], direction: 1) == "a")
    }
}
