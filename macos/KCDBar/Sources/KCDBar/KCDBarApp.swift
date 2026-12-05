import AppKit
import Combine
import SwiftUI
import KCDKit

@main
@MainActor
enum KCDBarApplication {
    static func main() {
        let application = NSApplication.shared
        application.setActivationPolicy(.accessory)
        let delegate = KCDBarAppDelegate()
        application.delegate = delegate
        application.run()
    }
}

@MainActor
final class KCDBarModel: ObservableObject {
    let client: IPCClient
    let deviceStore: DeviceStore
    let daemonControl: DaemonControl
    let pairing: PairingController
    let quickActions: QuickActionsController
    let notifications: NotificationController
    let preferences: KCDBarPreferences
    @Published var isDropTargeted = false
    @Published var isPanelOpen = false
    @Published var isModalPresented = false
    private var preferencesObservation: AnyCancellable?

    init() {
        let preferences = KCDBarPreferences()
        self.preferences = preferences
        let client = IPCClient(socketPath: preferences.resolvedSocketPath)
        self.client = client
        let store = DeviceStore()
        deviceStore = store
        daemonControl = DaemonControl()
        let pairing = PairingController(client: client, deviceStore: store)
        self.pairing = pairing
        let actions = QuickActionsController(client: client, deviceStore: store)
        quickActions = actions
        let notifications = NotificationController(client: client, store: store, pairing: pairing)
        self.notifications = notifications
        preferencesObservation = preferences.objectWillChange.sink { [weak self] _ in
            DispatchQueue.main.async { self?.objectWillChange.send() }
            DispatchQueue.main.async { self?.syncPlaybackWatch() }
        }
        store.setShareEventHandler { event in actions.handleShareEvent(event) }
        store.setNotificationEventHandler { event in notifications.handle(event) }
        // The status item and SwiftUI panel both derive from store state.
        // An explicit commit callback keeps them in sync through reconnect
        // bursts instead of depending on a single Observation re-arm.
        store.onStateChange = { [weak self] in
            guard let self else { return }
            self.objectWillChange.send()
            self.notifications.reconcilePairingNotifications()
        }
        store.start(client: client, includeMediaEvents: preferences.showPlaybackAnimation)
    }

    var dropTargetDevice: KCDDeviceSummary? {
        guard let device = DeviceStoreReducer.firstConnectedDevice(in: Array(deviceStore.state.devices.values)) else { return nil }
        return device
    }

    var menuBarPresentation: KCDMenuBarPresentation {
        DeviceStoreReducer.presentation(for: deviceStore.state)
    }

    var panelState: KCDPanelState {
        KCDPanelStateResolver.resolve(state: deviceStore.state, installation: daemonControl.installation)
    }

    func applySocketPath() {
        Task {
            await client.updateSocketPath(preferences.resolvedSocketPath)
            deviceStore.restart(client: client, includeMediaEvents: preferences.showPlaybackAnimation)
        }
    }

    func syncPlaybackWatch() {
        let enabled = preferences.showPlaybackAnimation
        deviceStore.restartMainWatch(client: client, includeMediaEvents: enabled)
        if enabled {
            deviceStore.stopMediaWatch()
        } else if isPanelOpen, deviceStore.state.devices.values.contains(where: { $0.connected && $0.state == "PAIRED" }) {
            deviceStore.startMediaWatch(client: client)
        }
    }

    func acceptDroppedFiles(_ urls: [URL]) -> Bool {
        guard let device = dropTargetDevice,
              deviceStore.state.capabilities?.plugins["Share"] != false else { return false }
        quickActions.sendFiles(urls, to: device.id)
        return true
    }
}

@MainActor
final class KCDBarAppDelegate: NSObject, NSApplicationDelegate, NSWindowDelegate {
    private var model: KCDBarModel!
    private var statusItem: NSStatusItem!
    private var statusDropView: KCDStatusDropView!
    private var statusButtonSquircleMask: CAShapeLayer?
    private var statusObservation: AnyCancellable?
    private var panel: KCDPanelWindow!
    private var panelHost: KCDPanelHostingController!
    private var settingsWindow: NSWindow?
    private var playbackAnimationTimer: Timer?
    private var playbackAnimationPhase = 0.0
    private var screenIsSleeping = false
    private var workspaceObservers: [NSObjectProtocol] = []
    private var localClickMonitor: Any?
    private var globalClickMonitor: Any?
    private var isPanelOpen: Bool { model?.isPanelOpen ?? false }

    /// Reports the running bundle and its icon metadata. Native notification
    /// identity comes from this bundle, not from the notification payload, so
    /// a missing icon here is the difference between a blank system identity
    /// slot and a missing remote-source attachment.
    private func logBundleIdentity() {
        let bundle = Bundle.main
        let iconFile = bundle.object(forInfoDictionaryKey: "CFBundleIconFile") as? String
        let iconName = bundle.object(forInfoDictionaryKey: "CFBundleIconName") as? String
        var iconResource = "nil"
        if let iconFile {
            let name = (iconFile as NSString).deletingPathExtension
            let ext = (iconFile as NSString).pathExtension
            iconResource = bundle.path(forResource: iconFile, ofType: nil)
                ?? bundle.path(forResource: name, ofType: ext.isEmpty ? "icns" : ext)
                ?? "nil"
        }
        NSLog("KCDBar: bundle identity path=\(bundle.bundleURL.path) id=\(bundle.bundleIdentifier ?? "nil") iconFile=\(iconFile ?? "nil") iconName=\(iconName ?? "nil") iconResource=\(iconResource)")
    }

    func applicationDidFinishLaunching(_ notification: Notification) {
        logBundleIdentity()
        statusItem = NSStatusBar.system.statusItem(withLength: 42)
        model = KCDBarModel()
        model.notifications.onOpenPanel = { [weak self] in
            guard let self, self.panel != nil else { return }
            self.showPanel()
        }

        let workspaceCenter = NSWorkspace.shared.notificationCenter
        workspaceObservers.append(workspaceCenter.addObserver(forName: NSWorkspace.screensDidSleepNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in
                self?.screenIsSleeping = true
                self?.updateStatusButton()
            }
        })
        workspaceObservers.append(workspaceCenter.addObserver(forName: NSWorkspace.screensDidWakeNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in
                self?.screenIsSleeping = false
                self?.updateStatusButton()
            }
        })
        workspaceObservers.append(workspaceCenter.addObserver(forName: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor in self?.updateStatusButton() }
        })

        guard let button = statusItem.button else {
            NSLog("KCDBar: status item did not provide a button")
            return
        }
        button.imagePosition = .imageLeading
        let view = KCDStatusDropView(frame: button.bounds)
        view.onClick = { [weak self] in self?.togglePanel() }
        view.canAcceptDrop = { [weak self] in
            guard let model = self?.model else { return false }
            return model.dropTargetDevice != nil && model.deviceStore.state.capabilities?.plugins["Share"] != false
        }
        view.onDrop = { [weak self] urls in _ = self?.model.acceptDroppedFiles(urls) }
        view.onDragTargetChanged = { [weak self] targeted in self?.model.isDropTargeted = targeted }
        view.toolTip = "Drop files to send to the connected phone"
        view.autoresizingMask = [.width, .height]
        button.addSubview(view)
        statusDropView = view
        button.setAccessibilityLabel("KCDBar. Drop files here to send to the connected phone.")
        updateStatusButton()
        statusItem.isVisible = model.preferences.showInMenuBar
        statusObservation = model.objectWillChange.sink { [weak self] _ in
            DispatchQueue.main.async {
                self?.updateStatusButton()
                self?.statusItem.isVisible = self?.model.preferences.showInMenuBar ?? true
            }
        }

        panel = KCDPanelWindow(contentRect: NSRect(x: 0, y: 0, width: 326, height: 300),
                               styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        panel.level = .statusBar
        panel.isFloatingPanel = true
        panel.hidesOnDeactivate = false
        panel.hasShadow = true
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.delegate = self

        panelHost = KCDPanelHostingController(rootView: KCDPanelRootView(model: model) { [weak self] in
            self?.showSettings()
        })
        panelHost.sizingOptions = [.preferredContentSize]
        panelHost.view.wantsLayer = true
        panelHost.view.layer?.cornerRadius = 17
        panelHost.view.layer?.masksToBounds = true
        panel.contentViewController = panelHost
        panel.onCancel = { [weak self] in self?.closePanel() }
    }

    private func togglePanel() {
        if isPanelOpen {
            closePanel()
        } else {
            showPanel()
        }
    }

    private func showSettings() {
        closePanel()
        if let settingsWindow {
            NSApp.activate(ignoringOtherApps: true)
            if !settingsWindow.isVisible {
                settingsWindow.center()
            }
            settingsWindow.makeKeyAndOrderFront(nil)
            return
        }
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 470, height: 410),
                              styleMask: [.titled, .closable, .miniaturizable], backing: .buffered, defer: false)
        window.title = "KCDBar Settings"
        window.isReleasedWhenClosed = false
        window.contentViewController = NSHostingController(
            rootView: KCDSettingsView(model: model, preferences: model.preferences)
        )
        // Assigning the hosting controller resizes the window to its content;
        // center after that so the final frame is centered rather than the
        // throwaway initial one.
        window.center()
        settingsWindow = window
        NSApp.activate(ignoringOtherApps: true)
        window.makeKeyAndOrderFront(nil)
    }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        showSettings()
        return true
    }

    private func showPanel() {
        guard let button = statusItem.button else {
            NSLog("KCDBar: cannot open panel because the status item button is unavailable")
            return
        }
        let availableHeight = max(180, (button.window?.screen?.visibleFrame.height ?? 720) - 20)
        let fitted = panelHost.sizeThatFits(in: NSSize(width: 320, height: availableHeight))
        let height = min(availableHeight, max(170, fitted.height))
        panel.setFrame(panelFrame(size: NSSize(width: 320, height: height), screen: button.window?.screen), display: true)
        model.isPanelOpen = true
        updateStatusItemBackground()
        installClickMonitors()
        panel.makeKeyAndOrderFront(nil)
        panelDidShow()
    }

    private func closePanel() {
        guard isPanelOpen else { return }
        removeClickMonitors()
        panel.orderOut(nil)
        panelDidClose()
        updateStatusItemBackground()
    }

    private func panelDidShow() {
        model.daemonControl.refreshInstallation()
        let mediaAvailable = model.deviceStore.state.capabilities?.plugins["MPRIS"] != false
        let phoneConnected = model.deviceStore.state.devices.values.contains { $0.state == "PAIRED" && $0.connected }
        if mediaAvailable && phoneConnected && !model.preferences.showPlaybackAnimation {
            model.deviceStore.startMediaWatch(client: model.client)
        }
    }

    private func panelDidClose() {
        model.isPanelOpen = false
        model.deviceStore.stopMediaWatch()
    }

    private func panelFrame(size: NSSize, screen: NSScreen?) -> NSRect {
        let visible = (screen ?? NSScreen.main)?.visibleFrame ?? NSRect(origin: .zero, size: size)
        let panelWidth = min(size.width, visible.width - 16)
        let panelHeight = min(size.height, visible.height - 16)
        let buttonFrame = statusButtonFrame
        let anchoredX = buttonFrame.flatMap { frame in
            frame.intersects((screen ?? NSScreen.main)?.frame ?? visible) ? frame.maxX - panelWidth : nil
        } ?? (visible.maxX - panelWidth - 8)
        let x = min(max(anchoredX, visible.minX + 8), visible.maxX - panelWidth - 8)
        let y = visible.maxY - panelHeight - 8
        return NSRect(x: x, y: y, width: panelWidth, height: panelHeight)
    }

    private func installClickMonitors() {
        localClickMonitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown]) { [weak self] event in
            guard let self, self.isPanelOpen else { return event }
            let location = NSEvent.mouseLocation
            if !self.model.isModalPresented && !self.panel.frame.contains(location) &&
                !(self.statusButtonFrame?.contains(location) ?? false) {
                self.closePanel()
            }
            return event
        }
        globalClickMonitor = NSEvent.addGlobalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown]) { [weak self] _ in
            Task { @MainActor in
                guard let self, self.isPanelOpen, !self.model.isModalPresented,
                      !self.panel.frame.contains(NSEvent.mouseLocation),
                      !(self.statusButtonFrame?.contains(NSEvent.mouseLocation) ?? false) else { return }
                self.closePanel()
            }
        }
    }

    private var statusButtonFrame: NSRect? {
        guard let button = statusItem.button, let window = button.window else { return nil }
        return window.convertToScreen(button.convert(button.bounds, to: nil))
    }

    private func updateStatusButton() {
        guard let button = statusItem?.button, let model else { return }
        let presentation = model.menuBarPresentation
        let symbol = model.isDropTargeted ? "tray.and.arrow.down.fill" : presentation.symbolName
        let accessibleStatus: String
        if model.isDropTargeted {
            accessibleStatus = "KCDBar, release to send files"
        } else {
            accessibleStatus = presentation.batteryText.map { "KCDBar, \(presentation.symbolName == "iphone.slash" ? "phone offline" : "phone connected"), \($0)" }
                ?? "KCDBar, \(presentation.symbolName == "iphone.slash" ? "phone offline" : "phone status")"
        }
        let connectedDevices = DeviceStoreReducer.orderedPairedDevices(in: Array(model.deviceStore.state.devices.values))
            .filter(\.connected)
        let availableMedia = connectedDevices.compactMap(\.media).filter(DeviceStoreReducer.isEligibleMedia)
        let currentMedia = availableMedia.first(where: \.isPlaying) ?? availableMedia.first
        let showPlaybackBars = currentMedia != nil && model.preferences.showPlaybackAnimation && !model.isDropTargeted
        let reduceMotion = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion
        let animatePlayback = currentMedia?.isPlaying == true && showPlaybackBars && !screenIsSleeping && !reduceMotion
        let image: NSImage?
        if showPlaybackBars {
            image = playbackBars(phase: playbackAnimationPhase, animated: animatePlayback)
        } else {
            image = statusPhoneImage(symbol: symbol, description: accessibleStatus)
        }
        button.image = image
        button.title = ""
        button.setAccessibilityLabel(accessibleStatus)
        button.setAccessibilityHelp("Opens KCDBar phone controls")
        let showBattery = !model.isDropTargeted && model.preferences.showBatteryPercentage &&
            presentation.symbolName != "iphone.slash"
        let battery = showBattery ? connectedDevices.first?.battery : nil
        let isCharging = battery?.charging == true
        let batteryText = battery.map { String(format: "%3d%%", $0.charge) } ?? "   "
        let titleAttributes: [NSAttributedString.Key: Any] = [
            .font: NSFont.monospacedDigitSystemFont(ofSize: 11, weight: .medium),
            .foregroundColor: isCharging ? NSColor.systemGreen : NSColor.labelColor,
        ]
        let title = NSMutableAttributedString(string: batteryText, attributes: titleAttributes)
        if isCharging {
            let symbol = NSImage(systemSymbolName: "bolt.fill", accessibilityDescription: "Charging")
            let configuration = NSImage.SymbolConfiguration(paletteColors: [.systemGreen])
            if let bolt = symbol?.withSymbolConfiguration(configuration) {
                title.append(NSAttributedString(string: " ", attributes: titleAttributes))
                let attachment = NSTextAttachment()
                let boltSize = NSSize(width: 11, height: 13)
                // Text attachments sit on the baseline by default, which pushes
                // the bolt above the digits. Center it on the cap height instead.
                let capHeight = (titleAttributes[.font] as? NSFont)?.capHeight ?? 8
                bolt.isTemplate = false
                attachment.image = bolt
                attachment.bounds = NSRect(x: 0, y: (capHeight - boltSize.height) / 2,
                                           width: boltSize.width, height: boltSize.height)
                title.append(NSAttributedString(attachment: attachment))
            }
        }
        button.attributedTitle = title
        statusItem.length = NSStatusItem.variableLength
        updateStatusItemBackground()
        if button.contentTintColor != nil { button.contentTintColor = nil }
        updatePlaybackAnimationTimer(isAnimating: animatePlayback)
        if statusDropView?.frame != button.bounds { statusDropView?.frame = button.bounds }
    }

    private func updateStatusItemBackground() {
        guard let button = statusItem?.button else { return }
        button.wantsLayer = true
        (button.cell as? NSButtonCell)?.highlightsBy = []
        if statusButtonSquircleMask == nil {
            let mask = CAShapeLayer()
            mask.fillColor = NSColor.white.cgColor
            statusButtonSquircleMask = mask
            button.layer?.mask = mask
        }
        statusButtonSquircleMask?.frame = button.bounds
        statusButtonSquircleMask?.path = squirclePath(in: button.bounds, radius: 8)
        button.layer?.backgroundColor = isPanelOpen
            ? NSColor.labelColor.withAlphaComponent(0.12).cgColor
            : NSColor.clear.cgColor
    }

    private func squirclePath(in rect: CGRect, radius: CGFloat) -> CGPath {
        let path = CGMutablePath()
        let r = min(radius, min(rect.width, rect.height) / 2)
        let control = r * 0.38
        path.move(to: CGPoint(x: rect.minX + r, y: rect.minY))
        path.addLine(to: CGPoint(x: rect.maxX - r, y: rect.minY))
        path.addCurve(to: CGPoint(x: rect.maxX, y: rect.minY + r),
                      control1: CGPoint(x: rect.maxX - r + control, y: rect.minY),
                      control2: CGPoint(x: rect.maxX, y: rect.minY + r - control))
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY - r))
        path.addCurve(to: CGPoint(x: rect.maxX - r, y: rect.maxY),
                      control1: CGPoint(x: rect.maxX, y: rect.maxY - r + control),
                      control2: CGPoint(x: rect.maxX - r + control, y: rect.maxY))
        path.addLine(to: CGPoint(x: rect.minX + r, y: rect.maxY))
        path.addCurve(to: CGPoint(x: rect.minX, y: rect.maxY - r),
                      control1: CGPoint(x: rect.minX + r - control, y: rect.maxY),
                      control2: CGPoint(x: rect.minX, y: rect.maxY - r + control))
        path.addLine(to: CGPoint(x: rect.minX, y: rect.minY + r))
        path.addCurve(to: CGPoint(x: rect.minX + r, y: rect.minY),
                      control1: CGPoint(x: rect.minX, y: rect.minY + r - control),
                      control2: CGPoint(x: rect.minX + r - control, y: rect.minY))
        path.closeSubpath()
        return path
    }

    private func playbackBars(phase: Double, animated: Bool) -> NSImage {
        let heights = (0..<8).map { index -> CGFloat in
            guard animated else { return [4, 5, 3, 6, 4, 5, 3, 6][index] }
            let bar = Double(index)
            let primary = sin(phase * (1.8 + bar * 0.09) + bar * 1.17)
            let secondary = sin(phase * 0.73 - bar * 0.61)
            return CGFloat(3.5 + abs(primary * 0.72 + secondary * 0.28) * 11)
        }
        let image = NSImage(size: NSSize(width: 22, height: 18), flipped: false) { rect in
            let glow = NSShadow()
            glow.shadowColor = NSColor.systemPurple.withAlphaComponent(0.32)
            glow.shadowBlurRadius = 2
            glow.set()
            NSColor(calibratedRed: 0.86, green: 0.79, blue: 1.0, alpha: 0.94).setFill()
            for (index, height) in heights.enumerated() {
                let x = 1.0 + CGFloat(index) * 2.55
                let bar = NSBezierPath(roundedRect: NSRect(x: x, y: (rect.height - height) / 2, width: 2.1, height: height),
                                       xRadius: 1.05, yRadius: 1.05)
                bar.fill()
            }
            return true
        }
        image.isTemplate = false
        image.accessibilityDescription = "Playing"
        return image
    }

    private func statusPhoneImage(symbol: String, description: String) -> NSImage? {
        guard let glyph = NSImage(systemSymbolName: symbol, accessibilityDescription: description)?
            .withSymbolConfiguration(NSImage.SymbolConfiguration(pointSize: 16, weight: .regular)) else { return nil }
        let image = NSImage(size: NSSize(width: 18, height: 18), flipped: false) { rect in
            glyph.draw(in: NSRect(x: 1, y: 1, width: 16, height: 16))
            return true
        }
        image.isTemplate = true
        return image
    }

    private func updatePlaybackAnimationTimer(isAnimating: Bool) {
        guard isAnimating else {
            playbackAnimationTimer?.invalidate()
            playbackAnimationTimer = nil
            return
        }
        guard playbackAnimationTimer == nil else { return }
        let timer = Timer(timeInterval: 1.0 / 20.0, repeats: true) { [weak self] _ in
            Task { @MainActor in
                guard let self, self.playbackAnimationTimer != nil,
                      let button = self.statusItem?.button else { return }
                self.playbackAnimationPhase += 1.0 / 20.0
                button.image = self.playbackBars(phase: self.playbackAnimationPhase, animated: true)
            }
        }
        RunLoop.main.add(timer, forMode: .common)
        playbackAnimationTimer = timer
    }

    private func removeClickMonitors() {
        if let localClickMonitor { NSEvent.removeMonitor(localClickMonitor) }
        if let globalClickMonitor { NSEvent.removeMonitor(globalClickMonitor) }
        localClickMonitor = nil
        globalClickMonitor = nil
    }

    func applicationWillTerminate(_ notification: Notification) {
        playbackAnimationTimer?.invalidate()
        for observer in workspaceObservers { NSWorkspace.shared.notificationCenter.removeObserver(observer) }
        closePanel()
        model.deviceStore.stop()
    }
}

@MainActor
private final class KCDPanelHostingController: NSHostingController<KCDPanelRootView> {}

@MainActor
private final class KCDPanelWindow: NSPanel {
    var onCancel: (() -> Void)?

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { false }

    override func cancelOperation(_ sender: Any?) {
        onCancel?()
    }
}

private struct KCDPanelRootView: View {
    @ObservedObject var model: KCDBarModel
    var onOpenSettings: () -> Void

    var body: some View {
        PanelView(
            state: model.panelState,
            capabilities: model.deviceStore.state.capabilities,
            daemonControl: model.daemonControl,
            pairing: model.pairing,
            notificationController: model.notifications,
            devices: Array(model.deviceStore.state.devices.values),
            notifications: model.deviceStore.state.notifications,
            quickActions: model.quickActions,
            isPanelOpen: model.isPanelOpen,
            transfers: model.deviceStore.state.transfers,
            modalStateChanged: { model.isModalPresented = $0 },
            onOpenSettings: onOpenSettings
        )
    }
}
