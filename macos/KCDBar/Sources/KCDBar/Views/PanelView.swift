import AppKit
import Foundation
import SwiftUI
import KCDKit
import UniformTypeIdentifiers

struct PanelView: View {
    let state: KCDPanelState
    let capabilities: KCDHelloResponse?
    let daemonControl: DaemonControl
    let pairing: PairingController
    @ObservedObject var notificationController: NotificationController
    var devices: [KCDDeviceSummary] = []
    var notifications: [KCDRemoteNotification] = []
    var quickActions: QuickActionsController
    var isPanelOpen = false
    var transfers: [KCDFileTransfer] = []
    var modalStateChanged: (Bool) -> Void = { _ in }
    var onOpenSettings: () -> Void = {}

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @State private var expandedDeviceID: String?
    @State private var otherDevicesExpanded = false
    @State private var moreActionsExpanded = true
    @State private var confirmation: Confirmation?
    @State private var isFileImporterPresented = false
    @State private var hoveredDeviceID: String?
    @State private var replies = KCDNotificationReplyModel()
    @State private var expandedNotificationID: String?
    @State private var hoveredNotificationID: String?
    @State private var dismissalState = KCDNotificationDismissalState()
    @State private var selectedMediaDeviceID: String?
    @State private var mediaPageDirection = 1
    @State private var lastMediaPageAt: Date?

    private enum Confirmation: Identifiable {
        case unpair(String), accept(String), refuse(String)
        var id: String {
            switch self {
            case .unpair(let id), .accept(let id), .refuse(let id): id
            }
        }
    }

    private var pairedDevices: [KCDDeviceSummary] {
        DeviceStoreReducer.orderedPairedDevices(in: devices).filter { $0.connected && !daemonStopped }
    }

    private var unpairedDevices: [KCDDeviceSummary] {
        devices.filter { $0.state != "PAIRED" || !$0.connected || daemonStopped }.sorted {
            let order = $0.name.localizedCaseInsensitiveCompare($1.name)
            return order == .orderedSame ? $0.id < $1.id : order == .orderedAscending
        }
    }

    private var firstConnectedDevice: KCDDeviceSummary? {
        DeviceStoreReducer.firstConnectedDevice(in: devices)
    }

    private var mediaChoices: [(device: KCDDeviceSummary, media: KCDMediaState)] {
        DeviceStoreReducer.mediaChoices(in: devices)
    }

    private var selectedMedia: (device: KCDDeviceSummary, media: KCDMediaState)? {
        let choices = mediaChoices
        let selectedID = KCDMediaSelection.resolvedDeviceID(
            selectedID: selectedMediaDeviceID,
            choices: choices.map { $0.device.id }
        )
        return choices.first { $0.device.id == selectedID }
    }

    private var selectedMediaIndex: Int {
        guard let selected = selectedMedia,
              let index = mediaChoices.firstIndex(where: { $0.device.id == selected.device.id }) else { return 0 }
        return index
    }

    private var selectedDeviceNotifications: [KCDRemoteNotification] {
        guard let id = selectedMedia?.device.id ?? firstConnectedDevice?.id else { return [] }
        return notifications.filter { $0.deviceID == id }
    }

    private func pageMedia(_ direction: Int) {
        let ids = mediaChoices.map { $0.device.id }
        let now = Date()
        if let lastMediaPageAt, now.timeIntervalSince(lastMediaPageAt) < 0.25 { return }
        guard direction != 0, ids.count > 1,
              let next = KCDMediaSelection.nextDeviceID(
                selectedID: selectedMedia?.device.id,
                choices: ids,
                direction: direction
              ) else { return }
        mediaPageDirection = direction
        selectedMediaDeviceID = next
        lastMediaPageAt = now
    }

    private var daemonStopped: Bool {
        if case .daemonStopped = state { return true }
        return false
    }

    private var confirmationPresented: Binding<Bool> {
        Binding(get: { confirmation != nil }, set: { if !$0 { confirmation = nil } })
    }

    private var mediaExpandedHeight: CGFloat {
        guard let media = selectedMedia?.media else { return 0 }
        return MediaCardView.expandedHeight(for: media, hasError: quickActions.error != nil)
    }

    var body: some View {
        VStack(spacing: 0) {
            CollapsingMediaScrollContainer(expandedHeight: mediaExpandedHeight,
                                           hasPlayer: selectedMedia != nil,
                                           isPanelOpen: isPanelOpen,
                                           reduceTransparency: reduceTransparency) { progress in
                ZStack {
                    if let media = selectedMedia {
                        MediaCardView(media: media.media, deviceID: media.device.id,
                                      connected: true, pluginEnabled: capabilities?.plugins["MPRIS"] != false,
                                      isPanelOpen: isPanelOpen, actions: quickActions, layout: .featured,
                                      collapseProgress: Double(progress), deviceName: media.device.name,
                                      pageIndex: selectedMediaIndex, pageCount: mediaChoices.count,
                                      onMediaPage: pageMedia)
                            .id(media.device.id)
                            .transition(.asymmetric(
                                insertion: .move(edge: mediaPageDirection >= 0 ? .trailing : .leading)
                                    .combined(with: .opacity),
                                removal: .move(edge: mediaPageDirection >= 0 ? .leading : .trailing)
                                    .combined(with: .opacity)
                            ))
                    }
                }
                .frame(maxWidth: .infinity, alignment: .top)
                .animation(reduceMotion ? nil : .easeInOut(duration: 0.26), value: selectedMedia?.device.id)
            } content: {
                VStack(alignment: .leading, spacing: 0) {
                    deviceList
                    divider
                    quickActionsSection
                    if !transfers.isEmpty { activitySection }
                    if !selectedDeviceNotifications.isEmpty { notificationSection }
                }
                .padding(.horizontal, 14)
                .padding(.bottom, 10)
            }

            footer
        }
        .frame(width: 320, height: 520)
        .background {
            let shape = RoundedRectangle(cornerRadius: 14, style: .continuous)
            if reduceTransparency {
                shape.fill(Color(nsColor: .windowBackgroundColor))
            } else if #available(macOS 26.0, *) {
                Color.clear.glassEffect(.regular, in: shape)
            } else {
                shape.fill(.ultraThinMaterial)
            }
        }
        .task(id: daemonStopped) { await daemonControl.refreshServiceStatus() }
        .onChange(of: mediaChoices.map { $0.device.id }) { _, ids in
            if let selected = selectedMediaDeviceID, !ids.contains(selected) {
                selectedMediaDeviceID = ids.first
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.2), value: expandedDeviceID)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.2), value: otherDevicesExpanded)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.2), value: moreActionsExpanded)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.24), value: selectedMedia?.device.id)
        .confirmationDialog(confirmationTitle, isPresented: confirmationPresented) {
            switch confirmation {
            case .unpair(let id):
                Button("Unpair", role: .destructive) { pairing.unpair(deviceID: id) }
            case .accept(let id):
                Button("Accept") { pairing.accept(deviceID: id) }
            case .refuse(let id):
                Button("Refuse", role: .destructive) { pairing.refuse(deviceID: id) }
            case nil:
                EmptyView()
            }
            Button("Cancel", role: .cancel) { confirmation = nil }
        } message: {
            Text(confirmationMessage)
        }
        .fileImporter(isPresented: $isFileImporterPresented, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard let firstConnectedDevice else { return }
            switch result {
            case .success(let urls): quickActions.sendFiles(urls, to: firstConnectedDevice.id)
            case .failure(let error): quickActions.reportError(error.localizedDescription)
            }
        }
        .onChange(of: isFileImporterPresented) { _, presented in
            modalStateChanged(presented || confirmationPresented.wrappedValue)
        }
        .onChange(of: confirmationPresented.wrappedValue) { _, presented in
            modalStateChanged(presented || isFileImporterPresented)
        }
        .task(id: feedbackKey) {
            guard !feedbackKey.isEmpty else { return }
            try? await Task.sleep(for: .seconds(4))
            guard !Task.isCancelled else { return }
            quickActions.clearFeedback()
        }
    }

    private var deviceList: some View {
        VStack(alignment: .leading, spacing: 2) {
            sectionHeading("Devices")
                .padding(.bottom, 3)
            ForEach(pairedDevices) { device in
                deviceRow(device)
                if expandedDeviceID == device.id { expandedDeviceDetails(device) }
            }
            if pairedDevices.isEmpty, !daemonStopped {
                Text("No connected devices")
                    .font(.system(size: 13)).foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, minHeight: 36, alignment: .leading)
            }
            otherDevicesDisclosure
            if daemonStopped { startDaemonRow }
        }
        .padding(.top, 10)
    }

    private func deviceRow(_ device: KCDDeviceSummary) -> some View {
        let isExpanded = expandedDeviceID == device.id
        let online = device.connected && !daemonStopped
        return Button {
            expandedDeviceID = isExpanded ? nil : device.id
        } label: {
            HStack(spacing: 9) {
                Image(systemName: device.type == "desktop" ? "desktopcomputer" : "iphone")
                    .font(.system(size: 12, weight: .medium))
                    .foregroundStyle(online ? Color.white : Color.secondary)
                    .frame(width: 28, height: 28)
                    .background(online ? Color.accentColor : Color.primary.opacity(0.07), in: Circle())
                Text(device.name)
                    .font(.system(size: 13, weight: .medium))
                    .lineLimit(1)
                    .foregroundStyle(online ? .primary : .secondary)
                Spacer(minLength: 4)
                Text(online ? (device.battery.map { "\($0.charge)%" } ?? "Connected") : "Offline")
                    .font(.system(size: 12, weight: .regular).monospacedDigit())
                    .foregroundStyle(online ? .secondary : .tertiary)
                Image(systemName: "chevron.right")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.tertiary)
                    .rotationEffect(.degrees(isExpanded ? 90 : 0))
                    .frame(width: 14)
            }
            .padding(.horizontal, 6)
            .frame(maxWidth: .infinity, minHeight: 36)
            .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            .background(hoveredDeviceID == device.id ? Color.primary.opacity(0.07) : .clear,
                        in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { hoveredDeviceID = $0 ? device.id : nil }
        .accessibilityLabel("\(device.name), \(online ? "connected" : "offline")\(device.battery.map { ", battery \($0.charge) percent" } ?? "")")
        .accessibilityHint(isExpanded ? "Hide device details" : "Show device details")
        .contextMenu {
            Button("Copy Device ID") {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(device.id, forType: .string)
            }
            Button("Unpair…", role: .destructive) { confirmation = .unpair(device.id) }
        }
    }

    @ViewBuilder
    private func expandedDeviceDetails(_ device: KCDDeviceSummary) -> some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(spacing: 12) {
                if let battery = device.battery {
                    Label("\(battery.charge)%\(battery.charging ? " Charging" : "")", systemImage: "battery.100percent")
                }
                if let network = networkDescription(device) {
                    Label(network, systemImage: "antenna.radiowaves.left.and.right")
                }
            }
            .font(.system(size: 12))
            .foregroundStyle(.secondary)
            Button("Unpair…", role: .destructive) { confirmation = .unpair(device.id) }
                .font(.system(size: 12))
                    .frame(minHeight: 36, alignment: .leading)
        }
        .padding(.leading, 37)
        .padding(.top, 3)
        .padding(.bottom, 6)
        .transition(.opacity.combined(with: .move(edge: .top)))
    }

    private var otherDevicesDisclosure: some View {
        VStack(alignment: .leading, spacing: 2) {
            Button { otherDevicesExpanded.toggle() } label: {
                HStack {
                    Text("Other Devices").font(.system(size: 13, weight: .medium)).foregroundStyle(.primary)
                    Text("\(unpairedDevices.count)").font(.system(size: 12)).foregroundStyle(.tertiary)
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.system(size: 10, weight: .semibold)).foregroundStyle(.tertiary)
                        .rotationEffect(.degrees(otherDevicesExpanded ? 90 : 0))
                }
                .padding(.horizontal, 6)
                .frame(maxWidth: .infinity, minHeight: 36)
                .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            .background(hoveredDeviceID == "__other_devices" ? Color.primary.opacity(0.07) : .clear,
                        in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
            .buttonStyle(.plain)
            .onHover { hoveredDeviceID = $0 ? "__other_devices" : nil }
            .accessibilityHint(otherDevicesExpanded ? "Hide nearby devices" : "Show nearby devices")

            if otherDevicesExpanded {
                if unpairedDevices.isEmpty {
                    Text("No other devices discovered.")
                        .font(.system(size: 12)).foregroundStyle(.secondary)
                        .frame(minHeight: 30, alignment: .leading)
                }
                ForEach(unpairedDevices) { candidate in unpairedDeviceRow(candidate) }
                HStack {
                    Spacer()
                    Button(pairing.isDiscovering ? "Stop Discovering" : "Discover Devices") {
                        pairing.setDiscovering(!pairing.isDiscovering)
                    }
                    .font(.system(size: 12, weight: .medium))
                    .disabled(pairing.busyDeviceID != nil)
                }
                .padding(.horizontal, 6)
                .frame(maxWidth: .infinity, minHeight: 36)
                if let error = pairing.error {
                    Text(error).font(.system(size: 12)).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
                }
            }
        }
    }

    @ViewBuilder
    private func unpairedDeviceRow(_ candidate: KCDDeviceSummary) -> some View {
        HStack(spacing: 8) {
            Image(systemName: candidate.type == "desktop" ? "desktopcomputer" : "iphone")
                .font(.system(size: 12)).foregroundStyle(.secondary).frame(width: 20)
            Text(candidate.name).font(.system(size: 13)).lineLimit(1)
            Spacer(minLength: 4)
            if candidate.state == "PAIR_REQUESTED_BY_PEER" {
                Button("Refuse") { confirmation = .refuse(candidate.id) }
                Button("Accept") { confirmation = .accept(candidate.id) }
            } else if candidate.state == "PAIR_REQUESTED" {
                Text(candidate.verificationKey ?? "Waiting…").font(.system(size: 11, design: .monospaced))
            } else if candidate.state == "PAIRED" {
                Text("Offline").foregroundStyle(.secondary)
                Button("Unpair…", role: .destructive) { confirmation = .unpair(candidate.id) }
            } else {
                Button("Pair") { pairing.requestPairing(deviceID: candidate.id) }
            }
        }
        .font(.system(size: 12))
        .frame(minHeight: 36)
        .disabled(pairing.busyDeviceID != nil)
        if candidate.state == "PAIR_REQUESTED_BY_PEER" {
            Text("Verification code: \(candidate.verificationKey ?? "Waiting…")")
                .font(.system(size: 11, design: .monospaced)).foregroundStyle(.secondary)
                .padding(.leading, 28)
        }
    }

    @ViewBuilder
    private var startDaemonRow: some View {
        HStack(spacing: 8) {
            Text("kcd is stopped").font(.system(size: 13)).foregroundStyle(.secondary)
            Spacer()
            Button(daemonControl.isStarting ? "Starting…" : "Start kcd") {
                Task { await daemonControl.start() }
            }
            .font(.system(size: 13, weight: .medium))
            .disabled(daemonControl.isChangingService)
        }
        .frame(minHeight: 38)
        if let error = daemonControl.startError {
            Text(error).font(.system(size: 12)).foregroundStyle(.red)
        }
    }

    private var quickActionsSection: some View {
        let device = firstConnectedDevice
        let plugins = capabilities?.plugins ?? [:]
        return VStack(alignment: .leading, spacing: 6) {
            HStack {
                sectionHeading("Quick Actions")
                Spacer()
                Button { moreActionsExpanded.toggle() } label: {
                    Image(systemName: moreActionsExpanded ? "chevron.down" : "chevron.right")
                        .font(.system(size: 10, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(moreActionsExpanded ? "Hide other quick actions" : "Show other quick actions")
                .help(moreActionsExpanded ? "Hide other quick actions" : "Show other quick actions")
            }
            HStack(spacing: 0) {
                actionButton("Ring", symbol: "bell", device: device, enabled: device != nil && plugins["FindMyPhone"] != false) {
                    if let device { quickActions.perform("findmyphone", deviceID: device.id, successMessage: "Phone is ringing") }
                }
                actionButton("Clipboard", symbol: "doc.on.clipboard", device: device, enabled: device != nil && plugins["Clipboard"] != false) {
                    if let device { quickActions.perform("clipboard_push", deviceID: device.id, successMessage: "Clipboard sent") }
                }
                actionButton("Send File", symbol: "paperplane", device: device, enabled: device != nil && plugins["Share"] != false) {
                    isFileImporterPresented = true
                }
            }
            if moreActionsExpanded {
              HStack(spacing: 0) {
                actionButton("Ping", symbol: "waveform", device: device, enabled: device != nil && plugins["Ping"] != false) {
                    if let device { quickActions.perform("ping", deviceID: device.id, successMessage: "Ping sent") }
                }
                actionButton(device?.sftp?.mounted == true ? "Unmount Files" : "Mount Files",
                             symbol: device?.sftp?.mounted == true ? "externaldrive.badge.minus" : "externaldrive",
                             device: device, enabled: device != nil && plugins["SFTP"] != false) {
                    if let device { quickActions.toggleSFTP(deviceID: device.id, mounted: device.sftp?.mounted == true) }
                }
                actionButton("Screenshot", symbol: "viewfinder", device: device, enabled: device != nil && plugins["Share"] != false) {
                    if let device { quickActions.captureScreenshot(to: device.id) }
                }
              }
            }
            if let error = quickActions.error {
                Text(error).font(.system(size: 12)).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
            } else if let message = quickActions.message {
                Text(message).font(.system(size: 12)).foregroundStyle(.secondary)
            }
            if let error = pairing.error {
                Text(error).font(.system(size: 12)).foregroundStyle(.red).fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.top, 9)
    }

    private func actionButton(_ title: String, symbol: String, device: KCDDeviceSummary?, enabled: Bool,
                              action: @escaping () -> Void) -> some View {
        Button(action: action) {
            VStack(spacing: 3) {
                Image(systemName: symbol)
                    .font(.system(size: 15, weight: .medium))
                    .frame(width: 36, height: 36)
                    .background(Color.primary.opacity(0.07), in: Circle())
                Text(title).font(.system(size: 11)).lineLimit(1).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, minHeight: 54)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(!enabled || quickActions.isBusy)
        .foregroundStyle(.primary)
        .help(device?.name ?? "No connected phone")
        .accessibilityLabel(title)
        .accessibilityHint(device?.name ?? "No connected phone")
    }

    private var activitySection: some View {
        VStack(alignment: .leading, spacing: 5) {
            divider
            sectionHeading("Recent Activity")
            ForEach(transfers.suffix(3).reversed()) { transfer in
                HStack(spacing: 6) {
                    Image(systemName: transfer.success == true ? "checkmark.circle" : transfer.success == false ? "xmark.circle" : "arrow.up.circle")
                        .foregroundStyle(transfer.success == false ? .red : .secondary)
                    Text(transfer.file).font(.system(size: 12)).lineLimit(1)
                    Spacer()
                    Text(activityStatus(transfer)).font(.system(size: 11)).foregroundStyle(.secondary)
                }
                .frame(minHeight: 28)
            }
        }
        .padding(.top, 2)
    }

    private var notificationSection: some View {
        VStack(alignment: .leading, spacing: 6) {
            divider
            sectionHeading("Notifications")
            ForEach(selectedDeviceNotifications.suffix(3).reversed()) { item in
                NotificationCardView(
                    item: item,
                    draft: Binding(
                        get: { replies.draft(for: item.id) },
                        set: { replies.setDraft($0, for: item.id) }
                    ),
                    phase: replies.phase(for: item.id),
                    isExpanded: expandedNotificationID == item.id,
                    isHovered: hoveredNotificationID == item.id,
                    isDismissing: dismissalState.contains(item.id),
                    canSend: replies.canSend(for: item.id, requestReplyID: item.requestReplyId),
                    onToggleReply: { toggleReply(for: item) },
                    onSend: { sendReply(item) },
                    onDismiss: { dismissNotification(item) },
                    onAction: { notificationController.perform(item, action: $0) }
                )
                .onHover { hoveredNotificationID = $0 ? item.id : nil }
                .transition(reduceMotion ? .opacity : .opacity.combined(with: .move(edge: .top)))
            }
            if let error = notificationController.error {
                Text(error)
                    .font(.system(size: 11))
                    .foregroundStyle(.red)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.18), value: selectedDeviceNotifications.map(\.id))
        .onChange(of: selectedDeviceNotifications.map(\.id)) { _, ids in
            replies.prune(keeping: Set(ids))
            dismissalState.retain(only: Set(ids))
            if let expanded = expandedNotificationID, !ids.contains(expanded) {
                expandedNotificationID = nil
            }
            if let hovered = hoveredNotificationID, !ids.contains(hovered) {
                hoveredNotificationID = nil
            }
        }
    }

    private func toggleReply(for item: KCDRemoteNotification) {
        guard item.requestReplyId != nil else { return }
        expandedNotificationID = expandedNotificationID == item.id ? nil : item.id
    }

    private func sendReply(_ item: KCDRemoteNotification) {
        guard let text = replies.beginSend(for: item.id, requestReplyID: item.requestReplyId) else { return }
        Task { @MainActor in
            do {
                try await notificationController.reply(item, message: text)
                replies.succeed(for: item.id)
            } catch {
                replies.fail(for: item.id, error: error.localizedDescription)
            }
        }
    }

    private func dismissNotification(_ item: KCDRemoteNotification) {
        guard dismissalState.begin(item.id) else { return }
        // Keep the reply layout as-is during dismissal: collapsing it while the
        // card is already fading produces the visible jump the user reported.
        Task { @MainActor in
            do {
                try await notificationController.dismiss(item)
                // The in-flight mark stays until the authoritative
                // notification list removes the card. IPC acceptance alone is
                // not a delivery acknowledgement.
            } catch {
                // The card remains present and usable after a failed request.
                dismissalState.fail(item.id)
            }
        }
    }

    private var footer: some View {
        VStack(spacing: 0) {
            divider
            HStack {
                Button(action: onOpenSettings) {
                    Label("Settings", systemImage: "gearshape")
                        .frame(minHeight: 36, alignment: .leading)
                }
                .keyboardShortcut(",", modifiers: .command)
                .buttonStyle(.plain)
                .foregroundStyle(.primary)
                Spacer()
                Button { NSApp.terminate(nil) } label: {
                    Label("Quit", systemImage: "power")
                        .frame(minHeight: 36, alignment: .trailing)
                }
                .buttonStyle(.plain)
                .foregroundStyle(.primary)
            }
        }
        .font(.system(size: 12))
        .padding(.horizontal, 14)
        .padding(.bottom, 4)
    }

    private var divider: some View {
        Divider().padding(.vertical, 7)
    }

    private var feedbackKey: String {
        [quickActions.message, quickActions.error].compactMap { $0 }.joined(separator: "|")
    }

    private var confirmationTitle: String {
        switch confirmation {
        case .unpair: "Unpair device?"
        case .accept: "Accept pairing?"
        case .refuse: "Refuse pairing?"
        case nil: "Pairing"
        }
    }

    private var confirmationMessage: String {
        if case .unpair = confirmation { return "This device will need to be paired again to reconnect." }
        return "Only accept if the verification code matches on both devices."
    }

    private func sectionHeading(_ title: String) -> some View {
        Text(title)
            .font(.system(size: 13, weight: .semibold))
            .foregroundStyle(.secondary)
            .frame(minHeight: 24, alignment: .leading)
    }

    private func networkDescription(_ device: KCDDeviceSummary) -> String? {
        guard let signal = device.signal?.signalStrengths.values.sorted(by: { $0.networkType < $1.networkType }).first else { return nil }
        return signal.networkDetailedType?.isEmpty == false ? signal.networkDetailedType : signal.networkType
    }

    private func activityStatus(_ transfer: KCDFileTransfer) -> String {
        if transfer.success == true { return transfer.direction == .sent ? "Sent" : "Received" }
        if transfer.success == false { return "Failed" }
        if let fraction = transfer.fractionCompleted { return "\(Int(fraction * 100))%" }
        return transfer.direction == .sent ? "Sending" : "Receiving"
    }
}

private struct CollapsingMediaScrollContainer<Player: View, Content: View>: View {
    let expandedHeight: CGFloat
    let hasPlayer: Bool
    let isPanelOpen: Bool
    let reduceTransparency: Bool
    private let player: (CGFloat) -> Player
    private let content: () -> Content

    @State private var scrollOffset: CGFloat = 0

    private var headerExpandedHeight: CGFloat {
        hasPlayer ? expandedHeight + 16 : 0
    }

    private var collapseDistance: CGFloat {
        max(0, headerExpandedHeight - 80)
    }

    private var progress: CGFloat {
        guard hasPlayer, collapseDistance > 0 else { return 0 }
        return min(1, max(0, scrollOffset / collapseDistance))
    }

    init(expandedHeight: CGFloat, hasPlayer: Bool, isPanelOpen: Bool,
         reduceTransparency: Bool,
         @ViewBuilder player: @escaping (CGFloat) -> Player,
         @ViewBuilder content: @escaping () -> Content) {
        self.expandedHeight = expandedHeight
        self.hasPlayer = hasPlayer
        self.isPanelOpen = isPanelOpen
        self.reduceTransparency = reduceTransparency
        self.player = player
        self.content = content
    }

    var body: some View {
        GeometryReader { scrollGeometry in
            ScrollViewReader { scrollProxy in
                ZStack(alignment: .top) {
                    ScrollView {
                        VStack(spacing: 0) {
                            if hasPlayer {
                                Color.clear
                                    .frame(height: headerExpandedHeight)
                                    .overlay(alignment: .topLeading) {
                                        ScrollOffsetProbe { scrollOffset = $0 }
                                            .frame(width: 1, height: 1)
                                            .allowsHitTesting(false)
                                    }
                                    .id("mediaTop")
                            }

                            content()
                                .frame(minHeight: hasPlayer
                                       ? max(0, scrollGeometry.size.height - headerExpandedHeight)
                                       : 0,
                                       alignment: .topLeading)

                            if hasPlayer {
                                Color.clear.frame(height: collapseDistance)
                            }

                            // SwiftUI's modifier is not sufficient on every
                            // macOS scrollbar preference; configure the actual
                            // enclosing NSScrollView as well.
                            PanelScrollConfigurator()
                                .frame(width: 1, height: 1)
                                .allowsHitTesting(false)
                        }
                    }
                    .scrollIndicators(.never)

                    if hasPlayer {
                        player(progress)
                            .frame(height: interpolate(expandedHeight, 72, progress))
                            .padding(.top, interpolate(8, 4, progress))
                            .padding(.horizontal, 14)
                            .frame(height: interpolate(headerExpandedHeight, 80, progress), alignment: .top)
                            .background {
                                Group {
                                    if reduceTransparency {
                                        Color(nsColor: .windowBackgroundColor)
                                    } else if #available(macOS 26.0, *) {
                                        Color.clear.glassEffect(.regular, in: Rectangle())
                                    } else {
                                        Rectangle().fill(.ultraThinMaterial)
                                    }
                                }
                                .opacity(progress)
                            }
                            .overlay(alignment: .bottom) {
                                Divider().padding(.horizontal, 14).opacity(progress)
                            }
                            .zIndex(1)
                    }
                }
                .onAppear {
                    if isPanelOpen, hasPlayer { scrollProxy.scrollTo("mediaTop", anchor: .top) }
                }
                .onChange(of: isPanelOpen) { _, isOpen in
                    guard isOpen, hasPlayer else { return }
                    scrollOffset = 0
                    scrollProxy.scrollTo("mediaTop", anchor: .top)
                }
            }
        }
    }

    private func interpolate(_ expanded: CGFloat, _ compact: CGFloat, _ progress: CGFloat) -> CGFloat {
        expanded + (compact - expanded) * progress
    }
}

/// Removes the scrollers from the SwiftUI ScrollView's backing NSScrollView.
/// `.scrollIndicators(.hidden)` is a SwiftUI hint; system scrollbar preferences
/// can still leave a legacy NSScroller visible.
private struct PanelScrollConfigurator: NSViewRepresentable {
    func makeNSView(context: Context) -> PanelScrollConfiguratorView {
        PanelScrollConfiguratorView()
    }

    func updateNSView(_ view: PanelScrollConfiguratorView, context: Context) {
        view.configureScrollView()
    }
}

private final class PanelScrollConfiguratorView: NSView {
    private weak var observedScrollView: NSScrollView?
    private var observations: [NSKeyValueObservation] = []
    private var scheduledRetry = false
    private var retryCount = 0

    override func viewDidMoveToSuperview() {
        super.viewDidMoveToSuperview()
        configureScrollView()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        configureScrollView()
        scheduleRetry()
    }

    override func layout() {
        super.layout()
        enforceHiddenScrollers()
    }

    func configureScrollView() {
        guard let scrollView = enclosingScrollView else {
            scheduleRetry()
            return
        }
        scheduledRetry = false
        retryCount = 0
        if observedScrollView !== scrollView {
            observations.removeAll()
            observedScrollView = scrollView
            observations = [
                scrollView.observe(\.hasVerticalScroller, options: [.new]) { [weak self] _, _ in
                    self?.enforceHiddenScrollers()
                },
                scrollView.observe(\.hasHorizontalScroller, options: [.new]) { [weak self] _, _ in
                    self?.enforceHiddenScrollers()
                },
                scrollView.observe(\.autohidesScrollers, options: [.new]) { [weak self] _, _ in
                    self?.enforceHiddenScrollers()
                },
            ]
        }
        enforceHiddenScrollers()
    }

    private func enforceHiddenScrollers() {
        guard let scrollView = observedScrollView ?? enclosingScrollView else {
            scheduleRetry()
            return
        }
        if observedScrollView == nil {
            configureScrollView()
            return
        }
        if scrollView.hasVerticalScroller {
            scrollView.hasVerticalScroller = false
        }
        if scrollView.hasHorizontalScroller {
            scrollView.hasHorizontalScroller = false
        }
        if !scrollView.autohidesScrollers {
            scrollView.autohidesScrollers = true
        }
    }

    /// The SwiftUI hierarchy can attach this probe before its enclosing
    /// NSScrollView exists. Retry once on the next run-loop turn instead of
    /// polling or installing repeated timers.
    private func scheduleRetry() {
        guard !scheduledRetry, retryCount < 3 else { return }
        scheduledRetry = true
        retryCount += 1
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.scheduledRetry = false
            self.configureScrollView()
        }
    }
}

private struct ScrollOffsetProbe: NSViewRepresentable {
    let onChange: (CGFloat) -> Void

    func makeNSView(context: Context) -> ScrollOffsetProbeView {
        let view = ScrollOffsetProbeView()
        view.onChange = onChange
        return view
    }

    func updateNSView(_ view: ScrollOffsetProbeView, context: Context) {
        view.onChange = onChange
        view.attachToScrollView()
    }
}

private final class ScrollOffsetProbeView: NSView {
    var onChange: ((CGFloat) -> Void)?
    private weak var observedClipView: NSClipView?
    private var boundsObserver: NSObjectProtocol?
    private var lastPublishedOffset: CGFloat?
    private var pendingOffset: CGFloat?
    private var publishScheduled = false

    override func viewDidMoveToSuperview() {
        super.viewDidMoveToSuperview()
        attachToScrollView()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        attachToScrollView()
    }

    func attachToScrollView() {
        guard let clipView = enclosingScrollView?.contentView else { return }
        guard observedClipView !== clipView else {
            publishOffset()
            return
        }

        detachFromScrollView()
        observedClipView = clipView
        clipView.postsBoundsChangedNotifications = true
        boundsObserver = NotificationCenter.default.addObserver(
            forName: NSView.boundsDidChangeNotification,
            object: clipView,
            queue: .main
        ) { [weak self] _ in
            self?.publishOffset()
        }
        publishOffset()
    }

    private func publishOffset() {
        let offset = max(0, observedClipView?.bounds.origin.y ?? 0)
        pendingOffset = offset
        guard !publishScheduled else { return }
        publishScheduled = true
        // updateNSView can call attachToScrollView synchronously; publishing
        // the state change on the next run-loop turn avoids mutating SwiftUI
        // state during a view update.
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.publishScheduled = false
            guard self.observedClipView != nil, let offset = self.pendingOffset else { return }
            self.pendingOffset = nil
            guard self.lastPublishedOffset.map({ abs($0 - offset) > 0.1 }) ?? true else { return }
            self.lastPublishedOffset = offset
            self.onChange?(offset)
        }
    }

    private func detachFromScrollView() {
        if let boundsObserver {
            NotificationCenter.default.removeObserver(boundsObserver)
            self.boundsObserver = nil
        }
        observedClipView = nil
        lastPublishedOffset = nil
        pendingOffset = nil
    }

    deinit {
        if let boundsObserver {
            NotificationCenter.default.removeObserver(boundsObserver)
        }
    }
}

@MainActor
private struct PanelPreview: View {
    let state: KCDPanelState
    let devices: [KCDDeviceSummary]

    var body: some View {
        let client = IPCClient()
        let store = DeviceStore()
        let pairing = PairingController(client: client, deviceStore: store)
        PanelView(state: state, capabilities: nil, daemonControl: DaemonControl(),
                  pairing: pairing,
                  notificationController: NotificationController(client: client, store: store, pairing: pairing),
                  devices: devices, quickActions: QuickActionsController(client: client, deviceStore: store))
    }
}

private func previewMedia(playing: Bool) -> KCDMediaState {
    let status = playing ? "Playing" : "Paused"
    let data = """
    {"player":"Music","title":"Midnight City","artist":"M83","album":"Hurry Up, We're Dreaming","albumArtUrl":"","length":229000,"pos":103000,"posAnchorMs":0,"isPlaying":\(playing),"volume":70,"canControl":true,"canGoNext":true,"canGoPrevious":true,"canPause":true,"canPlay":true,"canSeek":true,"playbackStatus":"\(status)"}
    """.data(using: .utf8)!
    return try! JSONDecoder().decode(KCDMediaState.self, from: data)
}

#Preview("Playing") {
    PanelPreview(state: .connected(KCDDeviceSummary(id: "p1", name: "BETHRÖ", type: "phone", state: "PAIRED", connected: true,
                                                    connectedSince: 1, battery: KCDBatteryStatus(charge: 55, charging: false, batteryAgeMs: 0),
                                                    media: previewMedia(playing: true))),
                 devices: [KCDDeviceSummary(id: "p1", name: "BETHRÖ", type: "phone", state: "PAIRED", connected: true,
                                             connectedSince: 1, battery: KCDBatteryStatus(charge: 55, charging: false, batteryAgeMs: 0),
                                             media: previewMedia(playing: true))])
}

#Preview("Paused") {
    let device = KCDDeviceSummary(id: "p1", name: "BETHRÖ", type: "phone", state: "PAIRED", connected: true,
                                 connectedSince: 1, media: previewMedia(playing: false))
    PanelPreview(state: .connected(device), devices: [device])
}

#Preview("No media") {
    let device = KCDDeviceSummary(id: "p1", name: "BETHRÖ", type: "phone", state: "PAIRED", connected: true)
    PanelPreview(state: .connected(device), devices: [device])
}

#Preview("Two devices") {
    let first = KCDDeviceSummary(id: "p1", name: "BETHRÖ", type: "phone", state: "PAIRED", connected: true,
                                connectedSince: 1, battery: KCDBatteryStatus(charge: 55, charging: false, batteryAgeMs: 0),
                                media: previewMedia(playing: true))
    let second = KCDDeviceSummary(id: "p2", name: "itel RS4", type: "phone", state: "PAIRED", connected: false,
                                 battery: KCDBatteryStatus(charge: 28, charging: false, batteryAgeMs: 0))
    PanelPreview(state: .connected(first), devices: [second, first])
}

#Preview("Offline") {
    let device = KCDDeviceSummary(id: "p1", name: "BETHRÖ", type: "phone", state: "PAIRED", connected: false)
    PanelPreview(state: .pairedOffline(device), devices: [device])
}

#Preview("Daemon stopped") {
    PanelPreview(state: .daemonStopped, devices: [])
}
