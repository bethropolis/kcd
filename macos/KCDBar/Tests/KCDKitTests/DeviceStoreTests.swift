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

    @Test func mediaWatchSnapshotHydratesSessionsForEveryConnectedDevice() throws {
        var state = DeviceStoreState()
        state.devices["phone-1"] = KCDDeviceSummary(
            id: "phone-1", name: "Pixel", type: "phone", state: "PAIRED", connected: true
        )
        state.devices["phone-2"] = KCDDeviceSummary(
            id: "phone-2", name: "iTel", type: "phone", state: "PAIRED", connected: true
        )

        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone-1","name":"Pixel","type":"phone","state":"PAIRED","connected":true,"media":{"player":"Spotify","title":"First album","isPlaying":true,"canControl":true,"playbackStatus":"Playing"}},{"id":"phone-2","name":"iTel","type":"phone","state":"PAIRED","connected":true,"media":{"player":"Music","title":"Second album","isPlaying":true,"canControl":true,"playbackStatus":"Playing"}}]}}"#)
        state = DeviceStoreReducer.reduceMediaWatch(state, item: .event(snapshot))

        #expect(DeviceStoreReducer.mediaChoices(in: Array(state.devices.values)).count == 2)
        #expect(state.devices["phone-1"]?.name == "Pixel")
        #expect(state.devices["phone-2"]?.media?.title == "Second album")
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
        pausedJSON.removeValue(forKey: "playbackStatus")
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

    @Test func mediaChoicesKeepRealPlayingAndPausedSessions() throws {
        let playing = try decodeMedia(#"{"player":"Music","title":"Playing","isPlaying":true,"canControl":true,"canPlay":true}"#)
        let paused = try decodeMedia(#"{"player":"Music","title":"Paused","isPlaying":false,"canControl":true,"canPlay":true}"#)
        let pausedUncontrollable = try decodeMedia(#"{"player":"Music","title":"Locked","isPlaying":false,"canControl":false,"canPlay":false}"#)
        let emptyTitle = try decodeMedia(#"{"player":"Music","title":"  ","isPlaying":true,"canControl":true,"playbackStatus":"Playing"}"#)
        let emptyPlayer = try decodeMedia(#"{"player":"","title":"Ghost","isPlaying":true,"canControl":true,"playbackStatus":"Playing"}"#)

        let devices = [
            KCDDeviceSummary(id: "playing", name: "A", type: "phone", state: "PAIRED",
                             connected: true, connectedSince: 1, media: playing),
            KCDDeviceSummary(id: "paused", name: "B", type: "phone", state: "PAIRED",
                             connected: true, connectedSince: 2, media: paused),
            KCDDeviceSummary(id: "locked", name: "C", type: "phone", state: "PAIRED",
                             connected: true, connectedSince: 3, media: pausedUncontrollable),
            KCDDeviceSummary(id: "empty", name: "D", type: "phone", state: "PAIRED",
                             connected: true, connectedSince: 4, media: emptyTitle),
            KCDDeviceSummary(id: "ghost", name: "E", type: "phone", state: "PAIRED",
                             connected: true, connectedSince: 5, media: emptyPlayer),
            KCDDeviceSummary(id: "offline", name: "F", type: "phone", state: "PAIRED",
                             connected: false, connectedSince: nil, media: playing),
            KCDDeviceSummary(id: "unpaired", name: "G", type: "phone", state: "UNPAIRED",
                             connected: true, connectedSince: 6, media: playing),
        ]

        let choices = DeviceStoreReducer.mediaChoices(in: devices)
        #expect(choices.map { $0.device.id } == ["playing", "paused"])
        #expect(paused.playbackStatus.isEmpty)
        #expect(DeviceStoreReducer.topMedia(in: devices)?.device.id == "playing")
    }

    @Test func secondDeviceMediaUpdateAddsCarouselChoice() throws {
        var state = DeviceStoreState()
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone-1","name":"A","type":"phone","state":"PAIRED","connected":true,"connectedSince":1},{"id":"phone-2","name":"B","type":"phone","state":"PAIRED","connected":true,"connectedSince":2}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))
        #expect(DeviceStoreReducer.mediaChoices(in: Array(state.devices.values)).isEmpty)

        for (id, title) in [("phone-1", "First"), ("phone-2", "Second")] {
            let update = try decodeEvent(#"{"type":"mpris.update","deviceId":"\#(id)","payload":{"player":"Music","title":"\#(title)","isPlaying":true,"canControl":true,"playbackStatus":"Playing"}}"#)
            state = DeviceStoreReducer.reduce(state, item: .event(update))
        }

        let choices = DeviceStoreReducer.mediaChoices(in: Array(state.devices.values))
        #expect(choices.map { $0.device.id } == ["phone-1", "phone-2"])
        #expect(KCDMediaSelection.nextDeviceID(selectedID: "phone-1", choices: choices.map { $0.device.id }, direction: 1) == "phone-2")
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

    @Test func iconUpdateKeepsNotificationAgeAndOrder() throws {
        var state = DeviceStoreState()
        let first = try decodeEvent(#"{"type":"notification","deviceId":"phone-1","timestamp":"2026-12-05T10:00:00Z","payload":{"id":"n1","appName":"Chat","title":"Ada","text":"Hello"}}"#)
        let second = try decodeEvent(#"{"type":"notification","deviceId":"phone-1","timestamp":"2026-12-05T10:00:05Z","payload":{"id":"n2","appName":"Mail","title":"Inbox","text":"New"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(first))
        state = DeviceStoreReducer.reduce(state, item: .event(second))
        let originalAge = try #require(state.notifications.first { $0.notificationID == "n1" }?.receivedAt)

        let icon = try decodeEvent(#"{"type":"notification","deviceId":"phone-1","timestamp":"2026-12-05T10:00:30Z","payload":{"id":"n1","appName":"Chat","title":"Ada","text":"Hello","iconPath":"/tmp/icon.png","payloadHash":"0123456789abcdef0123456789abcdef","iconUpdate":true}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(icon))

        #expect(state.notifications.map(\.notificationID) == ["n1", "n2"])
        let updated = try #require(state.notifications.first { $0.notificationID == "n1" })
        #expect(updated.receivedAt == originalAge)
        #expect(updated.appIconPath == "/tmp/icon.png")
        #expect(updated.payloadHash == "0123456789abcdef0123456789abcdef")

        let cancel = try decodeEvent(#"{"type":"notification.canceled","deviceId":"phone-1","payload":{"id":"n1"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(cancel))
        state = DeviceStoreReducer.reduce(state, item: .event(icon))
        #expect(state.notifications.map(\.notificationID) == ["n2"])
    }

    @Test func notificationUpdateKeepsPreviouslyResolvedIcon() throws {
        var state = DeviceStoreState()
        let first = try decodeEvent(#"{"type":"notification","deviceId":"phone","timestamp":"2026-12-05T10:00:00Z","payload":{"id":"n1","appName":"Snapchat","title":"Ada","text":"Hello","iconPath":"/tmp/snap.png","payloadHash":"0123456789abcdef0123456789abcdef"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(first))

        let update = try decodeEvent(#"{"type":"notification","deviceId":"phone","timestamp":"2026-12-05T10:00:05Z","payload":{"id":"n1","appName":"Snapchat","title":"Ada","text":"Updated"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(update))

        let card = try #require(state.notifications.first { $0.notificationID == "n1" })
        #expect(card.text == "Updated")
        #expect(card.appIconPath == "/tmp/snap.png")
        #expect(card.payloadHash == "0123456789abcdef0123456789abcdef")
    }

    @Test func sftpStateClearsOnDisconnectAndSnapshotDecidesReconnect() throws {
        var state = DeviceStoreState()
        let mounted = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone","name":"Phone","type":"phone","state":"PAIRED","connected":true,"sftp":{"mounted":true,"mountPoint":"/Volumes/phone-kcd-0123456789abcdef.localhost"}}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(mounted))
        #expect(state.devices["phone"]?.sftp?.mounted == true)

        let disconnected = try decodeEvent(#"{"type":"device.disconnected","deviceId":"phone"}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(disconnected))
        #expect(state.devices["phone"]?.sftp == nil)

        let reconnectNoMount = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone","name":"Phone","type":"phone","state":"PAIRED","connected":true}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(reconnectNoMount))
        #expect(state.devices["phone"]?.sftp == nil)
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

    @Test func connectionPresentationTogglesFromDiscoveryToConnected() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone","name":"Phone","type":"phone","state":"PAIRED","connected":false}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))
        #expect(DeviceStoreReducer.presentation(for: state).symbolName == "iphone.slash")

        let connected = try decodeEvent(#"{"type":"device.connected","deviceId":"phone","payload":{"connectedSince":123456789}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(connected))
        #expect(DeviceStoreReducer.presentation(for: state).symbolName == "iphone")

        let disconnected = try decodeEvent(#"{"type":"device.disconnected","deviceId":"phone"}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(disconnected))
        #expect(DeviceStoreReducer.presentation(for: state).symbolName == "iphone.slash")
    }

    @Test func connectedPairedDeviceIsNotMaskedByPairRequest() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[{"id":"phone","name":"Phone","type":"phone","state":"PAIRED","connected":true,"battery":{"charge":64,"charging":false,"batteryAgeMs":1000}}]}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(snapshot))

        let incoming = try decodeEvent(#"{"type":"pair.requested","deviceId":"tablet","payload":{"name":"Tablet","type":"tablet","verificationKey":"111 222"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(incoming))
        #expect(state.devices["tablet"]?.state == "PAIR_REQUESTED_BY_PEER")
        #expect(DeviceStoreReducer.presentation(for: state).symbolName == "iphone")
        #expect(DeviceStoreReducer.presentation(for: state).batteryText == " 64%")

        var outgoingState = state
        outgoingState.devices["laptop"] = KCDDeviceSummary(
            id: "laptop", name: "Laptop", type: "desktop", state: "UNPAIRED", connected: false
        )
        outgoingState = DeviceStoreReducer.pairingStarted(state: outgoingState, deviceID: "laptop", verificationKey: nil)
        #expect(DeviceStoreReducer.presentation(for: outgoingState).symbolName == "iphone")
    }

    @Test func discoverySymbolStillShowsWhenNoPairedDeviceIsConnected() throws {
        var state = DeviceStoreState()
        state = DeviceStoreReducer.reduce(state, item: .connection(.connected))
        let incoming = try decodeEvent(#"{"type":"pair.requested","deviceId":"tablet","payload":{"name":"Tablet","type":"tablet","verificationKey":"111 222"}}"#)
        state = DeviceStoreReducer.reduce(state, item: .event(incoming))
        #expect(DeviceStoreReducer.presentation(for: state).symbolName == "iphone.radiowaves.left.and.right")
    }

    @Test @MainActor func snapshotReadinessTracksInitialState() throws {
        let store = DeviceStore()
        #expect(!store.hasReceivedSnapshot)

        let snapshot = try decodeEvent(#"{"type":"state.snapshot","payload":{"devices":[]}}"#)
        store.apply(.event(snapshot))
        #expect(store.hasReceivedSnapshot)
    }

    @Test @MainActor func deviceStoreNotifiesOnEveryStateCommit() throws {
        let store = DeviceStore()
        var changes = 0
        store.onStateChange = { changes += 1 }

        store.apply(.connection(.connected))
        #expect(changes == 1)

        let disconnected = try decodeEvent(#"{"type":"device.disconnected","deviceId":"phone"}"#)
        store.apply(.event(disconnected))
        #expect(changes == 2)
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

    private func decodeMedia(_ json: String) throws -> KCDMediaState {
        try JSONDecoder.kcd.decode(KCDMediaState.self, from: Data(json.utf8))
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
