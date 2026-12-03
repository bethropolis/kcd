import Foundation
import Testing
@testable import KCDKit

struct NDJSONEventDecoderTests {
    @Test func decodesCapturedWatchSnapshotFixture() throws {
        let fixtureURL = try #require(Bundle.module.url(
            forResource: "kcd-watch-empty",
            withExtension: "ndjson",
            subdirectory: "Fixtures"
        ))
        let data = try Data(contentsOf: fixtureURL)
        var decoder = NDJSONEventDecoder()

        let events = decoder.append(data)

        #expect(events.count == 1)
        #expect(events[0].knownType == .stateSnapshot)
        #expect(events[0].timestamp == "2026-12-03T12:27:09.625452Z")
        let decodedSnapshot = try events[0].decodePayload(KCDSnapshot.self)
        let snapshot = try #require(decodedSnapshot)
        #expect(snapshot.devices.isEmpty)
    }

    @Test func buffersSplitLinesAndSkipsUnknownEventTypes() {
        var decoder = NDJSONEventDecoder()
        let firstPart = Data(#"{"type":"battery.update","seq":7,"deviceId":"phone"}"#.utf8)
        let secondPart = Data(("\n" + #"{"type":"future.event","seq":8}"# + "\n" + #"{"type":"device.connected","seq":9,"extra":"ignored"}"# + "\n").utf8)

        #expect(decoder.append(firstPart).isEmpty)
        let events = decoder.append(secondPart)

        #expect(events.map(\.type) == ["battery.update", "device.connected"])
        #expect(events.map(\.seq) == [7, 9])
        #expect(events[0].deviceId == "phone")
    }

    @Test func buffersPlainNDJSONFramesAcrossChunks() {
        var decoder = NDJSONLineDecoder()
        #expect(decoder.append(Data("{\"ok\":true".utf8)).isEmpty)
        let lines = decoder.append(Data("}\n{\"ok\":false}\n".utf8))
        #expect(lines == [Data("{\"ok\":true}".utf8), Data("{\"ok\":false}".utf8)])
    }

    @Test func derivesSocketPathLikeTheDaemon() {
        #expect(IPCClient.defaultSocketPath(environment: [:], homeDirectory: "/Users/demo") ==
                "/Users/demo/Library/Caches/kcd-run/kcd/kcd.sock")
        #expect(IPCClient.defaultSocketPath(
            environment: ["XDG_RUNTIME_DIR": "/run/user/501", "KCD_INSTANCE": "test instance"],
            homeDirectory: "/Users/demo"
        ) == "/run/user/501/kcd-test-instance/kcd.sock")
        #expect(IPCClient.defaultSocketPath(
            environment: ["XDG_RUNTIME_DIR": ""],
            homeDirectory: "/Users/demo"
        ) == "/Users/demo/Library/Caches/kcd-run/kcd/kcd.sock")
    }
}
