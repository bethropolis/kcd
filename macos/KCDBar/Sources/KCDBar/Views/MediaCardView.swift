import AppKit
import SwiftUI
import KCDKit

struct MediaCardView: View {
    enum Layout: Equatable { case featured, compact }

    static func expandedHeight(for media: KCDMediaState, hasError: Bool) -> CGFloat {
        (media.length > 0 ? 256 : 217) + (hasError ? 20 : 0)
    }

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
    private var collapse: CGFloat { min(1, max(0, collapseProgress)) }

    var body: some View {
        Group {
            if isCompact {
                VStack(spacing: 5) {
                    compactTrackHeader
                    if media.length > 0 { positionControls(progress: 0) }
                    transportControls
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 3)
            } else {
                featuredPlayer(progress: collapse)
            }
        }
        .contentShape(Rectangle())
        .background {
            if !isCompact {
                MediaSwipeScrollMonitor { direction in onMediaPage?(direction) }
            }
        }
        .onHover { isHovered = $0 }
        .simultaneousGesture(DragGesture(minimumDistance: 20).onEnded { value in
            guard !isCompact, isHovered, let onMediaPage,
                  abs(value.translation.width) > abs(value.translation.height) else { return }
            onMediaPage(value.translation.width < 0 ? 1 : -1)
        })
        .help(isCompact ? "Media controls for \(deviceName)" : "Scroll up or down over the player to adjust volume. Swipe horizontally to switch devices.")
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Media player for \(deviceName)")
        .onAppear { volumePosition = Double(max(0, media.volume)) }
        .onChange(of: media.volume) { _, value in
            if !isVolumeVisible { volumePosition = Double(min(100, max(0, value))) }
        }
        .onChange(of: deviceID) { _, _ in
            volumeDebounceTask?.cancel()
            volumePosition = Double(max(0, media.volume))
            isVolumeVisible = false
        }
        .onDisappear { volumeDebounceTask?.cancel() }
        .animation(reduceMotion ? .easeInOut(duration: 0.12) : nil, value: collapse)
    }

    private func featuredPlayer(progress: CGFloat) -> some View {
        let fullHeight = Self.expandedHeight(for: media, hasError: actions.error != nil)
        return GeometryReader { geometry in
            let width = geometry.size.width
            let p = progress
            let artSize = interpolate(112, 48, p)
            let artX = interpolate(width / 2, 24, p)
            let artY = interpolate(60, 28, p)
            let textWidth = max(32, width - 56 - 88 - 4)
            let titleWidth = interpolate(width, textWidth, p)
            let titleLeft = interpolate(0, 56, p)
            let titleX = titleLeft + titleWidth / 2
            let alignmentProgress = textAlignmentProgress(p)

            ZStack(alignment: .topLeading) {
                featuredArtwork(size: artSize, cornerRadius: interpolate(12, 8, p))
                    .position(x: artX, y: artY)

                transitioningText(media.title, size: interpolate(14, 12, p),
                                  weight: .semibold, width: titleWidth,
                                  alignmentProgress: alignmentProgress)
                    .accessibilityAddTraits(.isHeader)
                    .position(x: titleX, y: interpolate(130, 18, p))

                transitioningText(media.artist.isEmpty ? "Unknown Artist" : media.artist,
                                  size: interpolate(11, 10, p), width: titleWidth,
                                  alignmentProgress: alignmentProgress, secondary: true)
                    .position(x: titleX, y: interpolate(147, 35, p))

                if media.length > 0 {
                    positionControls(progress: p)
                        .frame(width: width, height: interpolate(31, 4, p))
                        .position(x: width / 2, y: interpolate(178, 66, p))
                }

                featuredTransportControls(progress: p)
                    .position(x: interpolate(width / 2, width - 44, p),
                              y: interpolate(media.length > 0 ? 226 : 187, 28, p))

                if let error = actions.error {
                    Text(error)
                        .font(.system(size: 10))
                        .foregroundStyle(.red)
                        .lineLimit(1)
                        .opacity(1 - p)
                        .position(x: width / 2, y: fullHeight - 8)
                }
            }
            .frame(width: width, height: geometry.size.height, alignment: .topLeading)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Media player for \(deviceName)")
        }
        .frame(height: interpolate(fullHeight, 72, progress))
    }

    private func featuredTransportControls(progress: CGFloat) -> some View {
        HStack(spacing: interpolate(32, 2, progress)) {
            featuredTransportButton("backward.fill", label: "Previous track",
                                    enabled: controlsEnabled && media.canGoPrevious,
                                    action: "Previous", progress: progress)
            featuredTransportButton(media.isPlaying ? "pause.fill" : "play.fill",
                                    label: media.isPlaying ? "Pause" : "Play",
                                    enabled: controlsEnabled && (media.isPlaying ? media.canPause : media.canPlay),
                                    action: media.isPlaying ? "Pause" : "Play", progress: progress)
            featuredTransportButton("forward.fill", label: "Next track",
                                    enabled: controlsEnabled && media.canGoNext,
                                    action: "Next", progress: progress)
        }
        .frame(height: interpolate(46, 28, progress))
    }

    private func featuredTransportButton(_ symbol: String, label: String, enabled: Bool,
                                         action: String, progress: CGFloat) -> some View {
        Button {
            actions.performMediaAction(deviceID: deviceID, player: media.player, action: action)
        } label: {
            Image(systemName: symbol)
                .font(.system(size: interpolate(20, 12, progress), weight: .medium))
                .foregroundStyle(.primary)
                .frame(width: interpolate(44, 28, progress), height: interpolate(44, 28, progress))
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled || actions.isPerformingAction)
        .accessibilityLabel(label)
        .help(label)
    }

    private func interpolate(_ expanded: CGFloat, _ compact: CGFloat, _ progress: CGFloat) -> CGFloat {
        expanded + (compact - expanded) * progress
    }

    private func textAlignmentProgress(_ progress: CGFloat) -> CGFloat {
        let phase = min(1, max(0, (progress - 0.2) / 0.6))
        return phase * phase * (3 - 2 * phase)
    }

    private func transitioningText(_ value: String, size: CGFloat, weight: Font.Weight? = nil,
                                   width: CGFloat, alignmentProgress: CGFloat,
                                   secondary: Bool = false) -> some View {
        let font = weight.map { Font.system(size: size, weight: $0) } ?? Font.system(size: size)
        let color: Color = secondary ? .secondary : .primary
        return ZStack {
            Text(value)
                .font(font)
                .foregroundStyle(color)
                .lineLimit(1)
                .truncationMode(.tail)
                .multilineTextAlignment(.center)
                .frame(width: width, alignment: .center)
                .opacity(1 - alignmentProgress)

            Text(value)
                .font(font)
                .foregroundStyle(color)
                .lineLimit(1)
                .truncationMode(.tail)
                .multilineTextAlignment(.leading)
                .frame(width: width, alignment: .leading)
                .opacity(alignmentProgress)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(value)
    }

    private func featuredArtwork(size: CGFloat, cornerRadius: CGFloat = 12) -> some View {
        MediaArtwork(source: media.albumArtUrl, title: media.title)
            .frame(width: size, height: size)
            .clipShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
            .shadow(color: .black.opacity(0.12), radius: 7, x: 0, y: 3)
            .overlay(alignment: .leading) {
                if isVolumeVisible, media.volume >= 0 {
                    VolumeLevelView(volume: Int(volumePosition))
                        .offset(x: -34)
                        .transition(.opacity.combined(with: .move(edge: .trailing)))
                }
            }
            .overlay {
                if !isCompact, controlsEnabled {
                    VolumeScrollCatcher { deltaX, deltaY in
                        guard isHovered else { return false }
                        if abs(deltaY) >= abs(deltaX), deltaY != 0, media.volume >= 0 {
                            adjustVolume(by: deltaY, increases: deltaY > 0)
                            return true
                        } else {
                            return false
                        }
                    }
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .accessibilityLabel("Hover and scroll horizontally to adjust volume")
                }
            }
            .accessibilityHidden(true)
    }

    private func adjustVolume(by delta: CGFloat, increases: Bool) {
        guard isHovered, media.volume >= 0, controlsEnabled, delta != 0 else { return }
        let step = max(1, Int((abs(delta) * 2).rounded()))
        let nextVolume = min(100, max(0, Int(volumePosition.rounded()) + (increases ? step : -step)))
        guard nextVolume != Int(volumePosition.rounded()) else { return }
        volumePosition = Double(nextVolume)
        withAnimation(.easeIn(duration: 0.14)) { isVolumeVisible = true }
        volumeDebounceTask?.cancel()
        volumeDebounceTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(240))
            guard !Task.isCancelled else { return }
            actions.setMediaVolume(deviceID: deviceID, player: media.player, volume: nextVolume)
            try? await Task.sleep(for: .milliseconds(800))
            guard !Task.isCancelled else { return }
            withAnimation(.easeOut(duration: 0.2)) { isVolumeVisible = false }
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

    @ViewBuilder
    private func positionControls(progress: CGFloat) -> some View {
        if media.isPlaying && isPanelOpen {
            TimelineView(.periodic(from: .now, by: 1.0 / 12.0)) { context in
                positionBar(at: Int64(context.date.timeIntervalSince1970 * 1000), progress: progress)
            }
        } else {
            positionBar(at: Int64(Date().timeIntervalSince1970 * 1000), progress: progress)
        }
    }

    private func positionBar(at nowMs: Int64, progress: CGFloat) -> some View {
        let live = media.livePosition(atUnixMillis: nowMs)
        let shown = isSeeking ? Int64(seekPosition) : live
        let timeOpacity = max(0, 1 - progress * 2)
        return VStack(spacing: 2 * timeOpacity) {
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
                .highPriorityGesture(DragGesture(minimumDistance: 0)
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
            .frame(height: interpolate(17, 4, progress))
            HStack {
                Text(formatTime(shown))
                Spacer()
                Text("−\(formatTime(max(0, media.length - shown)))")
            }
            .font(.system(size: 10).monospacedDigit())
            .foregroundStyle(.secondary)
            .frame(height: 12 * timeOpacity)
            .opacity(timeOpacity)
            .clipped()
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
            ForEach(0..<8) { index in
                Capsule()
                    .fill(volume >= (index + 1) * 12
                          ? Color(red: 0.48, green: 0.78, blue: 1.0)
                          : Color(red: 0.48, green: 0.78, blue: 1.0).opacity(0.22))
                    .frame(width: CGFloat(10 + (index % 4) * 3), height: 2)
            }
        }
        .frame(width: 22, height: 44, alignment: .leading)
        .animation(.easeOut(duration: 0.12), value: volume)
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
    override func scrollWheel(with event: NSEvent) {
        if onScroll?(event.deltaX, event.deltaY) != true {
            super.scrollWheel(with: event)
        }
    }
}

private struct MediaSwipeScrollMonitor: NSViewRepresentable {
    let onSwipe: (Int) -> Void

    func makeNSView(context: Context) -> MediaSwipeScrollMonitorView {
        let view = MediaSwipeScrollMonitorView()
        view.onSwipe = onSwipe
        return view
    }

    func updateNSView(_ view: MediaSwipeScrollMonitorView, context: Context) {
        view.onSwipe = onSwipe
    }

    static func dismantleNSView(_ view: MediaSwipeScrollMonitorView, coordinator: ()) {
        view.removeMonitor()
    }
}

private final class MediaSwipeScrollMonitorView: NSView {
    var onSwipe: ((Int) -> Void)?
    private var eventMonitor: Any?
    private var horizontalTravel: CGFloat = 0
    private var didPageInGesture = false
    private var resetTask: DispatchWorkItem?

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        installMonitor()
    }

    override func viewWillMove(toWindow newWindow: NSWindow?) {
        removeMonitor()
        super.viewWillMove(toWindow: newWindow)
    }

    func removeMonitor() {
        if let eventMonitor { NSEvent.removeMonitor(eventMonitor) }
        eventMonitor = nil
        resetTask?.cancel()
    }

    private func installMonitor() {
        guard eventMonitor == nil else { return }
        eventMonitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] event in
            guard let self, let window = self.window, event.window === window,
                  self.bounds.contains(self.convert(event.locationInWindow, from: nil)),
                  abs(event.deltaX) > abs(event.deltaY), event.deltaX != 0 else { return event }
            self.handleHorizontalScroll(event)
            return nil
        }
    }

    private func handleHorizontalScroll(_ event: NSEvent) {
        if event.phase == .began && event.momentumPhase.isEmpty {
            didPageInGesture = false
            horizontalTravel = 0
        }
        horizontalTravel += event.deltaX
        if !didPageInGesture, abs(horizontalTravel) >= 12 {
            didPageInGesture = true
            onSwipe?(horizontalTravel < 0 ? 1 : -1)
        }
        if event.phase == .ended || event.momentumPhase == .ended ||
            (event.phase.isEmpty && event.momentumPhase.isEmpty) {
            resetTask?.cancel()
            let reset = DispatchWorkItem { [weak self] in
                self?.didPageInGesture = false
                self?.horizontalTravel = 0
            }
            resetTask = reset
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.35, execute: reset)
        }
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
