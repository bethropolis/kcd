import AppKit
import SwiftUI
import KCDKit

struct MediaCardView: View {
    enum Layout: Equatable { case featured, compact, sticky }

    let media: KCDMediaState
    let deviceID: String
    let connected: Bool
    let pluginEnabled: Bool
    let isPanelOpen: Bool
    let actions: QuickActionsController
    var layout: Layout = .featured
    var collapseProgress: Double = 0
    var deviceName: String = ""
    var onMediaPage: ((Int) -> Void)?

    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    @State private var seekPosition: Double = 0
    @State private var isSeeking = false
    @State private var isSeekHovered = false
    @State private var volumePosition: Double = 0
    @State private var isHovered = false
    @State private var isVolumeVisible = false
    @State private var volumeDebounceTask: Task<Void, Never>?

    private var controlsEnabled: Bool {
        connected && pluginEnabled && !media.player.isEmpty
    }

    private var isCompact: Bool { layout == .compact }
    private var isSticky: Bool { layout == .sticky || (layout == .featured && collapseProgress >= 0.8) }

    var body: some View {
        VStack(spacing: isCompact || isSticky ? 4 : 8) {
            if isCompact {
                compactTrackHeader
                if media.length > 0 { positionControls }
                transportControls
            } else if isSticky {
                stickyTrackHeader
            } else {
                featuredTrackHeader
                if collapseProgress < 0.68, media.length > 0 {
                    positionControls.transition(.opacity)
                }
                if collapseProgress < 0.45 {
                    transportControls.transition(.opacity.combined(with: .move(edge: .top)))
                }
            }
            if let error = actions.error {
                Text(error).font(.system(size: 10)).foregroundStyle(.red)
                    .lineLimit(2).multilineTextAlignment(.center)
            }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, isCompact || isSticky ? 2 : 7)
        .contentShape(Rectangle())
        .onHover { isHovered = $0 }
        .simultaneousGesture(DragGesture(minimumDistance: 20).onEnded { value in
            guard !isCompact, isHovered, let onMediaPage,
                  abs(value.translation.width) > abs(value.translation.height) else { return }
            onMediaPage(value.translation.width < 0 ? 1 : -1)
        })
        .help(isCompact ? "Media controls for \(deviceName)" : "Media for \(deviceName). Scroll horizontally while hovered to switch devices.")
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Media player for \(deviceName)")
        .onAppear { volumePosition = Double(max(0, media.volume)) }
        .onChange(of: media.volume) { _, value in volumePosition = Double(max(0, value)) }
        .onChange(of: deviceID) { _, _ in
            volumeDebounceTask?.cancel()
            volumePosition = Double(max(0, media.volume))
            isVolumeVisible = false
        }
        .onChange(of: actions.isPerformingAction) { wasPerforming, isPerforming in
            if wasPerforming && !isPerforming && isVolumeVisible {
                withAnimation(.easeOut(duration: 0.18)) { isVolumeVisible = false }
            }
        }
        .onDisappear { volumeDebounceTask?.cancel() }
        .animation(reduceMotion ? nil : .spring(response: 0.34, dampingFraction: 0.86),
                   value: collapseProgress < 0.45)
    }

    private var artistText: some View {
        Text(media.artist.isEmpty ? "Unknown Artist" : media.artist)
            .font(.system(size: 11)).foregroundStyle(.secondary).lineLimit(1)
    }

    private var featuredTrackHeader: some View {
        let collapsed = collapseProgress >= 0.45
        let artSize = 112 - 64 * min(1, max(0, collapseProgress))
        let layout: AnyLayout = collapsed ? AnyLayout(HStackLayout(spacing: 9)) : AnyLayout(VStackLayout(spacing: 5))
        return layout {
            featuredArtwork(size: artSize)
            VStack(alignment: collapsed ? .leading : .center, spacing: 2) {
                Text(media.title)
                    .font(.system(size: collapsed ? 12 : 14, weight: .semibold))
                    .lineLimit(1)
                    .accessibilityAddTraits(.isHeader)
                artistText
            }
            .frame(maxWidth: .infinity, alignment: collapsed ? .leading : .center)
            if collapsed { miniTransportControls }
        }
        .frame(maxWidth: .infinity, minHeight: collapsed ? 52 : nil)
    }

    private var miniTransportControls: some View {
        HStack(spacing: 1) {
            miniTransportButton("backward.fill", label: "Previous track",
                                enabled: controlsEnabled && media.canGoPrevious, action: "Previous")
            miniTransportButton(media.isPlaying ? "pause.fill" : "play.fill",
                                label: media.isPlaying ? "Pause" : "Play",
                                enabled: controlsEnabled && (media.isPlaying ? media.canPause : media.canPlay),
                                action: media.isPlaying ? "Pause" : "Play")
            miniTransportButton("forward.fill", label: "Next track",
                                enabled: controlsEnabled && media.canGoNext, action: "Next")
        }
        .transition(.opacity.combined(with: .scale(scale: 0.9)))
    }

    private func miniTransportButton(_ symbol: String, label: String, enabled: Bool, action: String) -> some View {
        Button { actions.performMediaAction(deviceID: deviceID, player: media.player, action: action) } label: {
            Image(systemName: symbol)
                .font(.system(size: 11, weight: .semibold))
                .foregroundStyle(.primary)
                .frame(width: 27, height: 32)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled || actions.isPerformingAction)
        .accessibilityLabel(label)
    }

    private func featuredArtwork(size: CGFloat) -> some View {
        MediaArtwork(source: media.albumArtUrl, title: media.title)
            .frame(width: size, height: size)
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            .shadow(color: .black.opacity(0.12), radius: 7, x: 0, y: 3)
            .overlay(alignment: .leading) {
                if isVolumeVisible, media.volume >= 0 {
                    VolumeLevelView(volume: Int(volumePosition))
                        .offset(x: -34)
                        .transition(.opacity.combined(with: .move(edge: .trailing)))
                }
            }
            .overlay {
                if isSticky, media.volume >= 0, controlsEnabled {
                    VolumeScrollCatcher { deltaX, deltaY in
                        if abs(deltaX) > abs(deltaY), !isCompact, let onMediaPage {
                            onMediaPage(deltaX < 0 ? 1 : -1)
                            return true
                        }
                        if isSticky {
                            adjustVolume(by: deltaY)
                            return true
                        } else {
                            return false
                        }
                    }
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .accessibilityLabel("Scroll vertically to adjust volume")
                }
            }
            .accessibilityHidden(true)
    }

    private func adjustVolume(by deltaY: CGFloat) {
        guard media.volume >= 0, controlsEnabled, deltaY != 0 else { return }
        let step = max(1, Int((abs(deltaY) * 2).rounded()))
        let nextVolume = min(100, max(0, Int(volumePosition.rounded()) + (deltaY > 0 ? step : -step)))
        guard nextVolume != Int(volumePosition.rounded()) else { return }
        volumePosition = Double(nextVolume)
        withAnimation(.easeIn(duration: 0.14)) { isVolumeVisible = true }
        volumeDebounceTask?.cancel()
        volumeDebounceTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(240))
            guard !Task.isCancelled else { return }
            actions.setMediaVolume(deviceID: deviceID, player: media.player, volume: nextVolume)
        }
    }

    private var compactTrackHeader: some View {
        HStack(spacing: 8) {
            MediaArtwork(source: media.albumArtUrl, title: media.title)
                .frame(width: 38, height: 38)
                .clipShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(media.title).font(.system(size: 12, weight: .medium)).lineLimit(1)
                Text(media.artist.isEmpty ? "Unknown Artist" : media.artist)
                    .font(.system(size: 11)).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 0)
        }
    }

    private var stickyTrackHeader: some View {
        HStack(spacing: 8) {
            featuredArtwork(size: 38)
            VStack(alignment: .leading, spacing: 2) {
                Text(media.title).font(.system(size: 12, weight: .semibold)).lineLimit(1)
                artistText
            }
            Spacer(minLength: 2)
            miniTransportControls
        }
        .frame(maxWidth: .infinity, minHeight: 48)
    }

    @ViewBuilder
    private var positionControls: some View {
        if media.isPlaying && isPanelOpen {
            TimelineView(.periodic(from: .now, by: 1.0 / 12.0)) { context in
                positionBar(at: Int64(context.date.timeIntervalSince1970 * 1000))
            }
        } else {
            positionBar(at: Int64(Date().timeIntervalSince1970 * 1000))
        }
    }

    private func positionBar(at nowMs: Int64) -> some View {
        let live = media.livePosition(atUnixMillis: nowMs)
        let shown = isSeeking ? Int64(seekPosition) : live
        return VStack(spacing: 2) {
            GeometryReader { geometry in
                let fraction = min(1, max(0, Double(shown) / Double(max(media.length, 1))))
                ZStack(alignment: .leading) {
                    Capsule().fill(Color.primary.opacity(0.18))
                    Capsule().fill(Color.primary).frame(width: max(2, geometry.size.width * fraction))
                    if media.canSeek && (isSeekHovered || isSeeking) {
                        Circle().fill(Color.primary)
                            .frame(width: 8, height: 8)
                            .offset(x: min(max(0, geometry.size.width * fraction - 4), geometry.size.width - 8))
                    }
                }
                .frame(height: 3)
                .frame(maxHeight: .infinity)
                .contentShape(Rectangle().inset(by: -8))
                .onHover { isSeekHovered = $0 }
                .gesture(DragGesture(minimumDistance: 0)
                    .onChanged { value in
                        guard media.canSeek else { return }
                        isSeeking = true
                        seekPosition = Double(max(0, min(1, value.location.x / max(geometry.size.width, 1)))) * Double(media.length)
                    }
                    .onEnded { value in
                        guard media.canSeek else { return }
                        let fraction = max(0, min(1, value.location.x / max(geometry.size.width, 1)))
                        seekPosition = fraction * Double(media.length)
                        isSeeking = false
                        actions.seekMedia(deviceID: deviceID, player: media.player, position: Int64(seekPosition))
                    }
                )
                .allowsHitTesting(media.canSeek && controlsEnabled && isPanelOpen)
                .accessibilityElement()
                .accessibilityLabel("Playback position")
                .accessibilityValue("\(formatTime(shown)) of \(formatTime(media.length))")
                .accessibilityHidden(!media.canSeek)
                .accessibilityAdjustableAction { direction in
                    guard media.canSeek, controlsEnabled else { return }
                    let delta: Int64 = direction == .increment ? 5000 : -5000
                    actions.seekMedia(deviceID: deviceID, player: media.player,
                                     position: max(0, min(media.length, shown + delta)))
                }
            }
            .frame(height: 17)
            HStack {
                Text(formatTime(shown))
                Spacer()
                Text("−\(formatTime(max(0, media.length - shown)))")
            }
            .font(.system(size: 10).monospacedDigit())
            .foregroundStyle(.secondary)
        }
    }

    private var transportControls: some View {
        HStack(spacing: isCompact ? 24 : 32) {
            transportButton("backward.fill", label: "Previous track", enabled: controlsEnabled && media.canGoPrevious) {
                actions.performMediaAction(deviceID: deviceID, player: media.player, action: "Previous")
            }
            transportButton(media.isPlaying ? "pause.fill" : "play.fill",
                            label: media.isPlaying ? "Pause" : "Play",
                            enabled: controlsEnabled && (media.isPlaying ? media.canPause : media.canPlay)) {
                actions.performMediaAction(deviceID: deviceID, player: media.player,
                                           action: media.isPlaying ? "Pause" : "Play")
            }
            transportButton("forward.fill", label: "Next track", enabled: controlsEnabled && media.canGoNext) {
                actions.performMediaAction(deviceID: deviceID, player: media.player, action: "Next")
            }
        }
        .frame(maxWidth: .infinity, minHeight: isCompact ? 38 : 46)
    }

    private func transportButton(_ symbol: String, label: String, enabled: Bool,
                                 action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol)
                .font(.system(size: isCompact ? 16 : 20, weight: .medium))
                .foregroundStyle(.primary)
                .frame(width: 44, height: 44)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled || actions.isPerformingAction)
        .accessibilityLabel(label)
        .help(label)
    }

    private func formatTime(_ milliseconds: Int64) -> String {
        let totalSeconds = max(0, milliseconds / 1000)
        return "\(totalSeconds / 60):\(String(format: "%02d", totalSeconds % 60))"
    }
}

private struct VolumeLevelView: View {
    let volume: Int
    var body: some View {
        VStack(spacing: 4) {
            ForEach(0..<10) { index in
                Capsule()
                    .fill(volume >= (index + 1) * 10 ? Color.primary : Color.primary.opacity(0.22))
                    .frame(width: CGFloat(8) + CGFloat(index) * 1.4, height: 1.5)
            }
        }
        .frame(width: 24, height: 38)
        .accessibilityElement()
        .accessibilityLabel("Volume \(volume) percent")
    }
}

private struct VolumeScrollCatcher: NSViewRepresentable {
    let onScroll: (CGFloat, CGFloat) -> Bool

    func makeNSView(context: Context) -> VolumeScrollView {
        let view = VolumeScrollView()
        view.onScroll = onScroll
        return view
    }

    func updateNSView(_ view: VolumeScrollView, context: Context) {
        view.onScroll = onScroll
    }
}

private final class VolumeScrollView: NSView {
    var onScroll: ((CGFloat, CGFloat) -> Bool)?
    private var horizontalTravel: CGFloat = 0
    private var hasPagedHorizontalScroll = false
    private var resetHorizontalScroll: DispatchWorkItem?
    override func scrollWheel(with event: NSEvent) {
        if abs(event.deltaX) > abs(event.deltaY) {
            if event.phase == .began, event.momentumPhase.isEmpty {
                hasPagedHorizontalScroll = false
                horizontalTravel = 0
            }
            horizontalTravel += event.deltaX
            if !hasPagedHorizontalScroll, abs(horizontalTravel) >= 12 {
                _ = onScroll?(horizontalTravel.sign == .minus ? -12 : 12, 0)
                horizontalTravel = 0
                hasPagedHorizontalScroll = true
            }
            if event.phase == .ended || event.momentumPhase == .ended ||
                (event.phase.isEmpty && event.momentumPhase.isEmpty) {
                scheduleHorizontalReset(after: 0.35)
            }
        } else if event.deltaY != 0 {
            if onScroll?(0, event.deltaY) != true {
                super.scrollWheel(with: event)
            }
        }
    }

    private func scheduleHorizontalReset(after delay: TimeInterval) {
        resetHorizontalScroll?.cancel()
        let reset = DispatchWorkItem { [weak self] in
            self?.hasPagedHorizontalScroll = false
            self?.horizontalTravel = 0
        }
        resetHorizontalScroll = reset
        DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: reset)
    }
}

private struct MediaArtwork: View {
    let source: String
    let title: String
    @State private var localImage: NSImage?

    var body: some View {
        Group {
            if let url = safeURL, url.isFileURL, let localImage {
                Image(nsImage: localImage).resizable().scaledToFill()
            } else if let url = safeURL, url.scheme == "https" {
                AsyncImage(url: url) { phase in
                    if let image = phase.image { image.resizable().scaledToFill() }
                    else { placeholder }
                }
            } else {
                placeholder
            }
        }
        .task(id: source) {
            guard let url = safeURL, url.isFileURL else {
                localImage = nil
                return
            }
            let data = await Task.detached(priority: .utility) { try? Data(contentsOf: url) }.value
            localImage = data.flatMap(NSImage.init(data:))
        }
        .accessibilityLabel("Album art for \(title)")
    }

    private var safeURL: URL? {
        guard let url = URL(string: source), url.isFileURL || url.scheme == "https" else { return nil }
        return url
    }

    private var placeholder: some View {
        Rectangle().fill(Color.primary.opacity(0.04))
            .overlay { Image(systemName: "music.note").font(.system(size: 38)).foregroundStyle(.secondary) }
    }
}
