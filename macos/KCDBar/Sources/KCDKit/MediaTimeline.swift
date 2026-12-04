import Foundation

/// A local seek that is waiting for the phone's authoritative position update.
/// It keeps the visible timeline at the requested point (advancing while
/// playing) instead of snapping back to the previous cached position.
public struct KCDPendingSeek: Sendable, Equatable {
    public static let confirmationToleranceMs: Int64 = 1_500
    // Phone samples can lag a few seconds behind the cached timeline. Treat a
    // sample near the old timeline as stale rather than as a confirmed result.
    public static let baselineToleranceMs: Int64 = 5_000

    public let target: Int64
    public let baselinePos: Int64
    public let startedAtMs: Int64
    public let holdMs: Int64

    public init(target: Int64, baselinePos: Int64, startedAtMs: Int64, holdMs: Int64 = 4_000) {
        self.target = target
        self.baselinePos = baselinePos
        self.startedAtMs = startedAtMs
        self.holdMs = holdMs
    }

    public func displayedPosition(media: KCDMediaState, nowMs: Int64) -> Int64 {
        var value = max(0, target)
        if media.isPlaying {
            value += max(0, nowMs - startedAtMs)
        }
        if media.length > 0 {
            value = min(media.length, value)
        }
        return value
    }

    public func isExpired(nowMs: Int64) -> Bool {
        nowMs - startedAtMs > holdMs
    }

    /// True when a post-request sample agrees with the requested target within
    /// the documented tolerance. A sample still on the old baseline is not a
    /// confirmation and must not clear the pending target.
    public func isConfirmed(by media: KCDMediaState) -> Bool {
        guard media.posAnchorMs >= startedAtMs else { return false }
        return abs(media.pos - expectedTarget(for: media)) <= Self.confirmationToleranceMs
    }

    /// True when a sample still follows the old timeline. This is the stale
    /// pre-seek sample that arrives after the request but before the phone has
    /// applied it; keep showing the pending target.
    public func matchesBaseline(_ media: KCDMediaState) -> Bool {
        guard media.posAnchorMs >= startedAtMs else { return true }
        return abs(media.pos - expectedBaseline(for: media)) <= Self.baselineToleranceMs
    }

    /// True when a post-request sample follows neither the request nor the old
    /// timeline. That is an authoritative position from somewhere else, such
    /// as a phone-originated seek, and should win over the local preview.
    public func isAuthoritativelyDifferent(from media: KCDMediaState) -> Bool {
        guard media.posAnchorMs >= startedAtMs else { return false }
        return !isConfirmed(by: media) && !matchesBaseline(media)
    }

    private func expectedTarget(for media: KCDMediaState) -> Int64 {
        clamped(target + elapsed(for: media), length: media.length)
    }

    private func expectedBaseline(for media: KCDMediaState) -> Int64 {
        clamped(baselinePos + elapsed(for: media), length: media.length)
    }

    private func elapsed(for media: KCDMediaState) -> Int64 {
        guard media.isPlaying else { return 0 }
        return max(0, media.posAnchorMs - startedAtMs)
    }

    private func clamped(_ value: Int64, length: Int64) -> Int64 {
        let nonNegative = max(0, value)
        return length > 0 ? min(length, nonNegative) : nonNegative
    }
}
