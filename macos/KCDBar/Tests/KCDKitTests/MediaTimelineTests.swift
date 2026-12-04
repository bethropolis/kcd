import Foundation
import Testing
@testable import KCDKit

struct MediaTimelineTests {
    @Test func pendingSeekAdvancesWhilePlayingAndStaysPutWhenPaused() throws {
        let playing = try media(isPlaying: true, pos: 10_000, posAnchorMs: 1_000, length: 120_000)
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 10_000, startedAtMs: 1_000)
        #expect(pending.displayedPosition(media: playing, nowMs: 2_500) == 61_500)

        let paused = try media(isPlaying: false, pos: 10_000, posAnchorMs: 1_000, length: 120_000)
        #expect(pending.displayedPosition(media: paused, nowMs: 2_500) == 60_000)
    }

    @Test func pendingSeekClampsToTrackLength() throws {
        let media = try media(isPlaying: true, pos: 0, posAnchorMs: 1_000, length: 60_500)
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 0, startedAtMs: 1_000)
        #expect(pending.displayedPosition(media: media, nowMs: 2_000) == 60_500)
    }

    @Test func pendingSeekExpires() {
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 0, startedAtMs: 1_000, holdMs: 4_000)
        #expect(!pending.isExpired(nowMs: 5_000))
        #expect(pending.isExpired(nowMs: 5_001))
    }

    @Test func staleBaselineSampleDoesNotClearPendingSeek() throws {
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 10_000, startedAtMs: 1_000)
        let stale = try media(isPlaying: true, pos: 10_500, posAnchorMs: 1_500, length: 120_000)
        #expect(pending.matchesBaseline(stale))
        #expect(!pending.isConfirmed(by: stale))
        #expect(!pending.isAuthoritativelyDifferent(from: stale))

        // A phone sample can lag the cached timeline by a few seconds; it is
        // still stale, not evidence that the seek failed.
        let lagging = try media(isPlaying: true, pos: 12_000, posAnchorMs: 4_000, length: 120_000)
        #expect(pending.matchesBaseline(lagging))
        #expect(!pending.isAuthoritativelyDifferent(from: lagging))
    }

    @Test func targetSampleConfirmsForwardAndBackwardSeeks() throws {
        let forward = KCDPendingSeek(target: 60_000, baselinePos: 10_000, startedAtMs: 1_000)
        let confirmedForward = try media(isPlaying: true, pos: 60_500, posAnchorMs: 1_500, length: 120_000)
        #expect(forward.isConfirmed(by: confirmedForward))
        #expect(!forward.isAuthoritativelyDifferent(from: confirmedForward))

        let backward = KCDPendingSeek(target: 5_000, baselinePos: 60_000, startedAtMs: 1_000)
        let confirmedBackward = try media(isPlaying: true, pos: 5_500, posAnchorMs: 1_500, length: 120_000)
        #expect(backward.isConfirmed(by: confirmedBackward))
    }

    @Test func pausedSeekConfirmsAtTargetAndIgnoresBaseline() throws {
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 10_000, startedAtMs: 1_000)
        let baseline = try media(isPlaying: false, pos: 10_000, posAnchorMs: 1_500, length: 120_000)
        #expect(pending.matchesBaseline(baseline))
        #expect(!pending.isConfirmed(by: baseline))

        let target = try media(isPlaying: false, pos: 60_000, posAnchorMs: 1_500, length: 120_000)
        #expect(pending.isConfirmed(by: target))
    }

    @Test func phoneOriginatedSeekWinsWhenItMatchesNeitherTimeline() throws {
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 10_000, startedAtMs: 1_000)
        let phoneSeek = try media(isPlaying: true, pos: 30_000, posAnchorMs: 1_500, length: 120_000)
        #expect(!pending.matchesBaseline(phoneSeek))
        #expect(!pending.isConfirmed(by: phoneSeek))
        #expect(pending.isAuthoritativelyDifferent(from: phoneSeek))
    }

    @Test func olderAnchorIsNotTreatedAsAuthoritative() throws {
        let pending = KCDPendingSeek(target: 60_000, baselinePos: 10_000, startedAtMs: 1_000)
        let stale = try media(isPlaying: true, pos: 30_000, posAnchorMs: 500, length: 120_000)
        #expect(pending.matchesBaseline(stale))
        #expect(!pending.isConfirmed(by: stale))
        #expect(!pending.isAuthoritativelyDifferent(from: stale))
    }

    private func media(isPlaying: Bool, pos: Int64, posAnchorMs: Int64, length: Int64) throws -> KCDMediaState {
        let json = """
        {"player":"Music","title":"Track","length":\(length),"pos":\(pos),"posAnchorMs":\(posAnchorMs),"isPlaying":\(isPlaying),"canControl":true,"playbackStatus":"\(isPlaying ? "Playing" : "Paused")"}
        """
        return try JSONDecoder.kcd.decode(KCDMediaState.self, from: Data(json.utf8))
    }
}
