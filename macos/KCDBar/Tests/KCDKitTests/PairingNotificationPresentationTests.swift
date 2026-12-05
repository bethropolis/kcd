import Testing
@testable import KCDKit

struct PairingNotificationPresentationTests {
    @Test func nativeActionIdentifiersAreStable() {
        #expect(KCDPairingNotificationAction.accept.rawValue == "KCD_PAIR_ACCEPT")
        #expect(KCDPairingNotificationAction.deny.rawValue == "KCD_PAIR_DENY")
    }

    @Test func incomingRequestProducesActionableNotification() throws {
        var state = DeviceStoreState()
        state.devices["phone"] = summary(id: "phone", name: "Pixel", state: "PAIR_REQUESTED_BY_PEER",
                                         connected: true, verificationKey: "123 456")

        let pending = KCDPairingNotificationPolicy.pending(in: state)
        #expect(pending.count == 1)
        let request = try #require(pending.first)
        #expect(request.identifier == "kcd.pairing.phone")
        #expect(request.title == "Pairing request")
        #expect(request.body.contains("123 456"))
        #expect(KCDPairingNotificationPolicy.isCurrent(request, in: state))
    }

    @Test func outgoingOfflineAndDecidedRequestsAreExcluded() {
        var state = DeviceStoreState()
        state.devices["outgoing"] = summary(id: "outgoing", name: "Outgoing", state: "PAIR_REQUESTED",
                                            connected: true, verificationKey: "111 111")
        state.devices["offline"] = summary(id: "offline", name: "Offline", state: "PAIR_REQUESTED_BY_PEER",
                                           connected: false, verificationKey: "222 222")
        state.devices["paired"] = summary(id: "paired", name: "Paired", state: "PAIRED",
                                          connected: true, verificationKey: "333 333")
        state.devices["rejected"] = summary(id: "rejected", name: "Rejected", state: "UNPAIRED",
                                            connected: true, verificationKey: nil)

        #expect(KCDPairingNotificationPolicy.pending(in: state).isEmpty)
    }

    @Test func duplicateRequestKeepsOneStableIdentity() {
        var state = DeviceStoreState()
        state.devices["phone"] = summary(id: "phone", name: "Pixel", state: "PAIR_REQUESTED_BY_PEER",
                                         connected: true, verificationKey: "123 456")
        let first = KCDPairingNotificationPolicy.pending(in: state)
        let duplicate = KCDPairingNotificationPolicy.pending(in: state)
        #expect(first == duplicate)
        #expect(Set((first + duplicate).map(\.identifier)).count == 1)
    }

    @Test func multipleDevicesStaySeparateAndSorted() {
        var state = DeviceStoreState()
        state.devices["z-phone"] = summary(id: "z-phone", name: "Z Phone", state: "PAIR_REQUESTED_BY_PEER",
                                           connected: true, verificationKey: "999 999")
        state.devices["a-tablet"] = summary(id: "a-tablet", name: "A Tablet", state: "PAIR_REQUESTED_BY_PEER",
                                            connected: true, verificationKey: "111 111")

        let pending = KCDPairingNotificationPolicy.pending(in: state)
        #expect(pending.map(\.deviceID) == ["a-tablet", "z-phone"])
        #expect(Set(pending.map(\.identifier)).count == 2)
        #expect(pending[0].verificationKey == "111 111")
    }

    @Test func changedCodeMakesAnOldActionStale() throws {
        var state = DeviceStoreState()
        state.devices["phone"] = summary(id: "phone", name: "Pixel", state: "PAIR_REQUESTED_BY_PEER",
                                         connected: true, verificationKey: "123 456")
        let old = try #require(KCDPairingNotificationPolicy.pending(in: state).first)

        state.devices["phone"]?.verificationKey = "654 321"
        #expect(!KCDPairingNotificationPolicy.isCurrent(old, in: state))
        let refreshed = try #require(KCDPairingNotificationPolicy.pending(in: state).first)
        #expect(refreshed.verificationKey == "654 321")
        #expect(refreshed.identifier == old.identifier)
        #expect(KCDPairingNotificationPolicy.isCurrent(refreshed, in: state))
    }

    @Test func acceptedRejectedOrRemovedRequestsDisappear() {
        var state = DeviceStoreState()
        state.devices["phone"] = summary(id: "phone", name: "Pixel", state: "PAIR_REQUESTED_BY_PEER",
                                         connected: true, verificationKey: "123 456")

        state.devices["phone"]?.state = "PAIRED"
        #expect(KCDPairingNotificationPolicy.pending(in: state).isEmpty)

        state.devices["phone"]?.state = "UNPAIRED"
        #expect(KCDPairingNotificationPolicy.pending(in: state).isEmpty)

        state.devices.removeValue(forKey: "phone")
        #expect(KCDPairingNotificationPolicy.pending(in: state).isEmpty)
    }

    @Test func missingCodeUsesAFallbackWithoutInventingDigits() throws {
        var state = DeviceStoreState()
        state.devices["phone"] = summary(id: "phone", name: "Pixel", state: "PAIR_REQUESTED_BY_PEER",
                                         connected: true, verificationKey: nil)
        let request = try #require(KCDPairingNotificationPolicy.pending(in: state).first)

        #expect(request.verificationKey.isEmpty)
        #expect(request.body.contains("Open KCDBar"))
        #expect(!request.body.contains("Compare this code on both devices"))
    }

    private func summary(id: String, name: String, state: String, connected: Bool,
                         verificationKey: String?) -> KCDDeviceSummary {
        KCDDeviceSummary(id: id, name: name, type: "phone", state: state, connected: connected,
                         verificationKey: verificationKey)
    }
}
