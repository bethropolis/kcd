import Foundation
import Testing
@testable import KCDKit

struct DeviceStoreTests {
    @Test func snapshotAndBatteryEventsUpdateMenuBarPresentation() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone-1","name":"Pixel","type":"phone","state":"PAIRED","connected":true,"battery":{"charge":72,"charging":false,"batteryAgeMs":1000}}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))

        #expect(DeviceStoreReducer.presentation(for: state) == KCDMenuBarPresentation(symbolName: "iphone", batteryText: " 72%"))

        let batteryUpdate = try decodeEvent(#"{"type":"battery.update","deviceId":"phone-1","payload":{"charge":81,"charging":true}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(batteryUpdate))
        #expect(DeviceStoreReducer.presentation(for: state).batteryText == " 81%")
        #expect(state.devices["phone-1"]?.battery?.charging == true)
    }

    @Test func disconnectedDaemonDimsOfflineIconAndRetainsSnapshot() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone-1","name":"Pixel","type":"phone","state":"PAIRED","connected":true}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))
        state = DeviceStoreReducer.reduce(state, item: .connection(.reconnecting))

        #expect(!state.daemonConnected)
        #expect(state.devices["phone-1"] != nil)
        #expect(DeviceStoreReducer.presentation(for: state) == KCDMenuBarPresentation(symbolName: "iphone.slash", opacity: 0.45))
    }

    @Test func mediaWatchConnectionUpdatesDoNotChangeMainConnectionState() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let capabilities = KCDHelloResponse(apiVersion: 2, daemonVersion: "dev", commands: [], events: [], optInEvents: [], plugins: [:], features: [])
        state = DeviceStoreReducer.reduceMediaWatch(state, item: .connection(.reconnecting))
        state = DeviceStoreReducer.reduceMediaWatch(state, item: .capabilities(capabilities))
        state = DeviceStoreReducer.reduceMediaWatch(state, item: .connection(.connected))
        #expect(state.daemonConnected)
        #expect(state.capabilities == nil)
    }

    @Test func primaryPairedDevicePrefersConnectedPhoneAcrossViews() {
        let offline = KCDDeviceSummary(id: "a", name: "A phone", type: "phone", state: "PAIRED", connected: false)
        let online = KCDDeviceSummary(id: "z", name: "Z phone", type: "phone", state: "PAIRED", connected: true)
        #expect(DeviceStoreReducer.primaryPairedDevice(in: [offline, online]) == online)
        #expect(DeviceStoreReducer.primaryPairedDevice(in: [offline]) == offline)
    }

    @Test func connectedDeviceOrderingUsesConnectionAgeAndMediaStaysWithFirstDevice() throws {
        let mediaData = #"{"player":"Music","title":"Track","artist":"Artist","length":60000,"pos":1000,"isPlaying":true,"canControl":true,"canGoNext":true,"canGoPrevious":true,"canPause":true,"canPlay":true,"canSeek":true,"playbackStatus":"Playing"}"#.data(using: .utf8)!
        let media = try JSONDecoder.kcd.decode(KCDMediaState.self, from: mediaData)
        let first = KCDDeviceSummary(id: "first", name: "Z Phone", type: "phone", state: "PAIRED",
                                     connected: true, connectedSince: 10)
        let second = KCDDeviceSummary(id: "second", name: "A Phone", type: "phone", state: "PAIRED",
                                      connected: true, connectedSince: 20, media: media)
        let offline = KCDDeviceSummary(id: "offline", name: "Offline", type: "phone", state: "PAIRED", connected: false)

        #expect(DeviceStoreReducer.orderedPairedDevices(in: [offline, second, first]).map(\.id) == ["first", "second", "offline"])
        #expect(DeviceStoreReducer.firstConnectedDevice(in: [offline, second, first])?.id == "first")
        #expect(DeviceStoreReducer.topMedia(in: [offline, second, first])?.device.id == nil)

        let firstWithMedia = KCDDeviceSummary(id: first.id, name: first.name, type: first.type, state: first.state,
                                              connected: true, connectedSince: first.connectedSince, media: media)
        #expect(DeviceStoreReducer.topMedia(in: [offline, second, firstWithMedia])?.device.id == "first")
        var playingState = DeviceStoreState()
        playingState.daemonConnected = true
        playingState.devices = ["first": firstWithMedia]
        #expect(DeviceStoreReducer.presentation(for: playingState).isPlaying)
        let pausedObject = try JSONSerialization.jsonObject(with: mediaData)
        var pausedJSON = try #require(pausedObject as? [String: Any])
        pausedJSON["isPlaying"] = false
        pausedJSON["playbackStatus"] = "Paused"
        let pausedData = try JSONSerialization.data(withJSONObject: pausedJSON)
        let pausedMedia = try JSONDecoder.kcd.decode(KCDMediaState.self, from: pausedData)
        let pausedDevice = KCDDeviceSummary(id: "first", name: "Z Phone", type: "phone", state: "PAIRED",
                                            connected: true, connectedSince: 10, media: pausedMedia)
        #expect(DeviceStoreReducer.topMedia(in: [pausedDevice])?.device.id == "first")
        var presentationState = DeviceStoreState()
        presentationState.daemonConnected = true
        presentationState.devices = ["first": pausedDevice]
        #expect(!DeviceStoreReducer.presentation(for: presentationState).isPlaying)
        #expect(KCDIPCEventType.menuBarEventsWithMedia.contains("mpris.update"))
        #expect(!KCDIPCEventType.menuBarEvents.contains("mpris.update"))
    }

    @Test func connectionEventsUpdateConnectedSinceForStableOrdering() throws {
        var state = DeviceStoreState()
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone","name":"Phone","type":"phone","state":"PAIRED","connected":false}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))
        let connected = try decodeEvent(#"{"type":"device.connected","deviceId":"phone","payload":{"connectedSince":123456789}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(connected))
        #expect(state.devices["phone"]?.connectedSince == 123456789)
        let disconnected = try decodeEvent(#"{"type":"device.disconnected","deviceId":"phone"}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(disconnected))
        #expect(state.devices["phone"]?.connectedSince == nil)
    }

    @Test func snapshotAndSftpEventsKeepMountToggleStateCurrent() throws {
        var state = DeviceStoreState()
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone","name":"Phone","type":"phone","state":"PAIRED","connected":true,"sftp":{"mounted":true,"mountPoint":"/tmp/kcd-sftp"}}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))
        #expect(state.devices["phone"]?.sftp == KCDSftpMountState(mounted: true, mountPoint: "/tmp/kcd-sftp"))

        let unmounted = try decodeEvent(#"{"type":"sftp.unmounted","deviceId":"phone","payload":{"mountPoint":"/tmp/kcd-sftp"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(unmounted))
        #expect(state.devices["phone"]?.sftp == nil)

        let mounted = try decodeEvent(#"{"type":"sftp.mounted","deviceId":"phone","payload":{"mountPoint":"/tmp/kcd-sftp"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(mounted))
        #expect(state.devices["phone"]?.sftp == KCDSftpMountState(mounted: true, mountPoint: "/tmp/kcd-sftp"))
    }

    @Test func pairingRequestUsesRadioSymbolUntilResolved() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let request = try decodeEvent(#"{"type":"pair.requested","deviceId":"phone-2","payload":{"name":"Phone","type":"phone","verificationKey":"123 456"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(request))

        #expect(state.devices["phone-2"]?.verificationKey == "123 456")
        #expect(state.devices["phone-2"]?.state == "PAIR_REQUESTED_BY_PEER")
        #expect(DeviceStoreReducer.presentation(for: state).symbolName == "iphone.radiowaves.left.and.right")
    }

    @Test func outgoingPairRequestAndExplicitDecisionsUpdateDeviceState() throws {
        var state = DeviceStoreState()
        state.devices["phone"] = KCDDeviceSummary(id: "phone", name: "Phone", type: "phone", state: "UNPAIRED", connected: false)
        state = DeviceStoreReducer.pairingStarted(state, deviceID: "phone", verificationKey: nil)
        #expect(state.devices["phone"]?.state == "PAIR_REQUESTED")

        let request = try decodeEvent(#"{"type":"pair.requested","deviceId":"phone","payload":{"name":"Phone","type":"phone","direction":"outgoing","verificationKey":"654 321"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(request))
        #expect(state.devices["phone"]?.state == "PAIR_REQUESTED")
        #expect(state.devices["phone"]?.verificationKey == "654 321")

        state = DeviceStoreReducer.pairingAccepted(state, deviceID: "phone")
        #expect(state.devices["phone"]?.state == "PAIRED")
        #expect(state.devices["phone"]?.verificationKey == nil)
        state = DeviceStoreReducer.pairingRefused(state, deviceID: "phone")
        #expect(state.devices["phone"]?.state == "UNPAIRED")
    }

    @Test func shareProgressAndCompletionAreRecordedPerDeviceAndFile() throws {
        var state = DeviceStoreState()
        let progress = try decodeEvent(#"{"type":"share.progress","deviceId":"phone-1","payload":{"file":"photo.jpg","current":524288,"total":1048576}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(progress))
        #expect(state.transfers.count == 1)
        #expect(state.transfers[0].file == "photo.jpg")
        #expect(state.transfers[0].fractionCompleted == 0.5)

        let failure = try decodeEvent(#"{"type":"share.complete","deviceId":"phone-1","payload":{"file":"photo.jpg","success":false,"error":"connection timed out"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(failure))
        #expect(state.transfers.count == 1)
        #expect(state.transfers[0].success == false)
        #expect(state.transfers[0].error == "connection timed out")
    }

    @Test func shareProgressRetainsLocalSendDirectionAndInfersPhoneReceive() throws {
        var state = DeviceStoreState()
        let outgoing = KCDFileTransfer(deviceID: "phone-1", file: "out.jpg", direction: .sent)
        state = DeviceStoreReducer.transferStarted(state, transfer: outgoing)
        let outgoingProgress = try decodeEvent(#"{"type":"share.progress","deviceId":"phone-1","payload":{"file":"out.jpg","current":5,"total":10}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(outgoingProgress))

        let incomingProgress = try decodeEvent(#"{"type":"share.progress","deviceId":"phone-1","payload":{"file":"in.jpg","current":5,"total":10}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(incomingProgress))
        #expect(state.transfers.first(where: { $0.file == "out.jpg" })?.direction == .sent)
        #expect(state.transfers.first(where: { $0.file == "in.jpg" })?.direction == .received)
    }

    @Test func mediaUpdatesDecodeLivePositionAndClearEndedSessions() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone-1","name":"Pixel","type":"phone","state":"PAIRED","connected":true}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))

        let update = try decodeEvent(#"{"type":"mpris.update","deviceId":"phone-1","payload":{"player":"spotify","title":"Track","artist":"Artist","album":"Record","albumArtUrl":"file:///tmp/art.jpg","length":180000,"pos":5000,"posAnchorMs":100000,"isPlaying":true,"canControl":true,"canSeek":true,"canPlay":true,"canPause":true,"canGoNext":true,"canGoPrevious":true,"playbackStatus":"Playing"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(update))
        #expect(state.devices["phone-1"]?.media?.title == "Track")
        #expect(state.devices["phone-1"]?.media?.albumArtUrl == "file:///tmp/art.jpg")
        #expect(state.devices["phone-1"]?.media?.livePosition(atUnixMillis: 105000) == 10000)

        let ended = try decodeEvent(#"{"type":"mpris.update","deviceId":"phone-1","payload":{}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(ended))
        #expect(state.devices["phone-1"]?.media == nil)
        #expect(!KCDIPCEventType.menuBarEvents.contains(KCDIPCEventType.mprisUpdate.rawValue))
    }

    @Test func notificationsUpdateInPlaceAndCancelOnlyForTheirDevice() throws {
        var state = DeviceStoreState()
        let first = try decodeEvent(#"{"type":"notification","deviceId":"phone-1","payload":{"id":"n1","appName":"Chat","title":"Ada","text":"Hello","requestReplyId":"r1","actions":["Open"]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(first))
        #expect(state.notifications.count == 1)
        #expect(state.notifications[0].requestReplyId == "r1")
        #expect(state.notifications[0].actions == ["Open"])

        let update = try decodeEvent(#"{"type":"notification","deviceId":"phone-1","payload":{"id":"n1","appName":"Chat","title":"Ada","text":"Updated"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(update))
        #expect(state.notifications.count == 1)
        #expect(state.notifications[0].text == "Updated")

        let sameIDOtherDevice = try decodeEvent(#"{"type":"notification","deviceId":"phone-2","payload":{"id":"n1","appName":"Mail","title":"New","text":"Message"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(sameIDOtherDevice))
        let cancel = try decodeEvent(#"{"type":"notification.canceled","deviceId":"phone-1","payload":{"id":"n1"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(cancel))
        #expect(state.notifications.count == 1)
        #expect(state.notifications[0].deviceID == "phone-2")
    }

    @Test @MainActor func mediaWatchStartsAndStopsOnlyWhenRequested() {
        let store = DeviceStore()
        #expect(!store.mediaWatchActive)
        store.startMediaWatch(client: IPCClient(socketPath: "/tmp/kcdbar-test-\(UUID().uuidString).sock"))
        #expect(store.mediaWatchActive)
        store.stopMediaWatch()
        #expect(!store.mediaWatchActive)
    }

    @Test func panelResolverCoversInstallationDaemonAndDeviceStates() {
        let installed = KCDInstallationState.ready
        var state = DeviceStoreState()
        #expect(KCDPanelStateResolver.resolve(state: state, installation: .notInstalled) == .notInstalled)
        #expect(KCDPanelStateResolver.resolve(state: state, installation: .binaryMissing) == .binaryMissing)
        #expect(KCDPanelStateResolver.resolve(state: state, installation: .launchAgentMissing) == .launchAgentMissing)
        #expect(KCDPanelStateResolver.resolve(state: state, installation: installed) == .daemonStopped)

        state.daemonConnected = true
        state.capabilities = KCDHelloResponse(apiVersion: 1, daemonVersion: "old", commands: [], events: [], optInEvents: [], plugins: [:], features: [])
        #expect(KCDPanelStateResolver.resolve(state: state, installation: installed) == .incompatibleDaemon(version: 1))

        state.capabilities = KCDHelloResponse(apiVersion: 2, daemonVersion: "dev", commands: [], events: [], optInEvents: [], plugins: [:], features: [])
        #expect(KCDPanelStateResolver.resolve(state: state, installation: installed) == .noPairedDevice([]))
        state.devices["phone"] = KCDDeviceSummary(id: "phone", name: "Phone", type: "phone", state: "PAIRED", connected: false)
        #expect(KCDPanelStateResolver.resolve(state: state, installation: installed) == .pairedOffline(state.devices["phone"]!))
        state.devices["phone"]?.connected = true
        #expect(KCDPanelStateResolver.resolve(state: state, installation: installed) == .connected(state.devices["phone"]!))
    }

    private func decodeEvent(_ json: String) throws -> KCDIPCEvent {
        var decoder = NDJSONEventDecoder()
        let events = decoder.append(Data((json + "\n").utf8))
        guard let event = events.first else {
            throw DecodingError.dataCorrupted(.init(codingPath: [], debugDescription: "fixture did not decode as a known event"))
        }
        return event
    }
}
