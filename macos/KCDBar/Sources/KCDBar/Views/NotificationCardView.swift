import AppKit
import Foundation
import SwiftUI
import KCDKit

struct NotificationCardView: View {
    let item: KCDRemoteNotification
    @Binding var draft: String
    let phase: KCDNotificationReplyPhase
    let isExpanded: Bool
    let isHovered: Bool
    let isDismissing: Bool
    let canSend: Bool
    let onToggleReply: () -> Void
    let onSend: () -> Void
    let onDismiss: () -> Void
    let onAction: (String) -> Void

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @FocusState private var replyFocused: Bool
    @State private var isMessageExpanded = false

    private var parts: KCDNotificationPresentation.Message {
        KCDNotificationPresentation.message(
            appName: item.appName,
            title: item.title,
            text: item.text,
            ticker: item.ticker,
            conversation: item.conversation
        )
    }

    private var replyCapable: Bool {
        !(item.requestReplyId ?? "").isEmpty
    }

    private var splitActions: (inline: [String], overflow: [String]) {
        KCDNotificationPresentation.splitActions(item.actions, inlineLimit: 2)
    }

    private var canExpandMessage: Bool {
        !parts.body.isEmpty && (parts.body.count > 140 || parts.body.contains("\n"))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 7) {
            HStack(alignment: .top, spacing: 8) {
                NotificationAppIconView(
                    appName: item.appName,
                    iconPath: item.appIconPath,
                    payloadHash: item.payloadHash
                )

                VStack(alignment: .leading, spacing: 3) {
                    HStack(spacing: 6) {
                        Text(parts.header)
                            .font(.system(size: 12, weight: .semibold))
                            .lineLimit(1)
                            .truncationMode(.tail)
                        Spacer(minLength: 4)
                        Text(item.receivedAt, style: .relative)
                            .font(.system(size: 9))
                            .foregroundStyle(.tertiary)
                            .fixedSize()
                    }

                    if let sender = parts.sender {
                        Text(sender)
                            .font(.system(size: 11, weight: .medium))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    if let title = parts.title {
                        Text(title)
                            .font(.system(size: 11))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    if !parts.body.isEmpty {
                        Text(parts.body)
                            .font(.system(size: 12))
                            .foregroundStyle(.primary.opacity(0.88))
                            .lineLimit(isMessageExpanded ? nil : 3)
                            .textSelection(.enabled)
                        if canExpandMessage {
                            Button(isMessageExpanded ? "Less" : "More") {
                                withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.16)) {
                                    isMessageExpanded.toggle()
                                }
                            }
                            .font(.system(size: 10, weight: .medium))
                            .buttonStyle(.plain)
                            .foregroundStyle(.secondary)
                            .accessibilityLabel(isMessageExpanded ? "Show less message" : "Show full message")
                        }
                    }
                }

                dismissControl
            }

            if replyCapable {
                if isExpanded {
                    replyComposer
                } else {
                    replyButton
                }
            }

            actionRow
        }
        .padding(9)
        .opacity(isDismissing ? 0.65 : 1)
        .allowsHitTesting(!isDismissing)
        .background {
            let shape = RoundedRectangle(cornerRadius: 10, style: .continuous)
            if reduceTransparency {
                shape.fill(Color(nsColor: .windowBackgroundColor))
            } else {
                shape.fill(.ultraThinMaterial)
            }
        }
        .overlay {
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(Color.primary.opacity(isHovered ? 0.15 : 0.08), lineWidth: 1)
        }
        .shadow(color: .black.opacity(isHovered ? 0.13 : 0.07),
                radius: isHovered ? 7 : 5, x: 0, y: 2)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.16), value: isHovered)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.18), value: isExpanded)
        .animation(reduceMotion ? nil : .easeInOut(duration: 0.16), value: isMessageExpanded)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: isDismissing)
        .onChange(of: isExpanded) { _, expanded in
            if expanded {
                DispatchQueue.main.async { replyFocused = true }
            } else {
                replyFocused = false
            }
        }
        .onChange(of: item.id) { _, _ in
            isMessageExpanded = false
        }
        .accessibilityElement(children: .contain)
    }

    private var dismissControl: some View {
        // Keep the same X in the same frame while the request is in flight.
        // Replacing it with a spinner changes the control's identity and
        // produces the flicker reported when closing a card.
        Button(action: onDismiss) {
            Image(systemName: "xmark")
                .font(.system(size: 10, weight: .semibold))
                .frame(width: 24, height: 24)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .foregroundStyle(.secondary)
        .opacity(isDismissing ? 0.45 : 1)
        .disabled(isDismissing)
        .accessibilityLabel("Dismiss \(parts.header) notification")
        .accessibilityValue(isDismissing ? "Dismissing" : "")
    }

    private var replyButton: some View {
        Button(action: onToggleReply) {
            Label("Reply", systemImage: "arrowshape.turn.up.left.fill")
                .font(.system(size: 11, weight: .medium))
        }
        .buttonStyle(.bordered)
        .controlSize(.small)
        .accessibilityHint("Opens an inline reply field")
    }

    private var replyComposer: some View {
        VStack(alignment: .leading, spacing: 5) {
            HStack(spacing: 6) {
                TextField("Reply…", text: $draft)
                    .textFieldStyle(.roundedBorder)
                    .font(.system(size: 12))
                    .focused($replyFocused)
                    .submitLabel(.send)
                    .disabled(phase.isSending)
                    .onSubmit {
                        if canSend { onSend() }
                    }
                    .onExitCommand {
                        if !phase.isSending { onToggleReply() }
                    }
                    .accessibilityLabel("Reply message")

                Button(action: onSend) {
                    if phase.isSending {
                        ProgressView().controlSize(.small)
                    } else {
                        Text("Send")
                    }
                }
                .font(.system(size: 11, weight: .semibold))
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
                .disabled(!canSend || phase.isSending)
                .accessibilityLabel(phase.isSending ? "Sending reply" : "Send reply")
            }

            HStack(spacing: 6) {
                if phase.isSent {
                    Label("Sent", systemImage: "checkmark.circle.fill")
                        .foregroundStyle(.green)
                } else if phase.isSending {
                    Text("Sending…")
                        .foregroundStyle(.secondary)
                } else if let error = phase.error {
                    Text(error)
                        .foregroundStyle(.red)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 0)
                Button("Close") { onToggleReply() }
                    .buttonStyle(.plain)
                    .foregroundStyle(.secondary)
                    .disabled(phase.isSending)
            }
            .font(.system(size: 10))
        }
    }

    @ViewBuilder
    private var actionRow: some View {
        if !item.actions.isEmpty {
            HStack(spacing: 6) {
                ForEach(Array(splitActions.inline.indices), id: \.self) { index in
                    let action = splitActions.inline[index]
                    Button(action) { onAction(action) }
                        .font(.system(size: 10, weight: .medium))
                        .buttonStyle(.bordered)
                        .controlSize(.mini)
                        .lineLimit(1)
                        .help(action)
                }
                if !splitActions.overflow.isEmpty {
                    Menu {
                        ForEach(Array(splitActions.overflow.indices), id: \.self) { index in
                            let action = splitActions.overflow[index]
                            Button(action) { onAction(action) }
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                            .font(.system(size: 11, weight: .medium))
                    }
                    .menuStyle(.borderlessButton)
                    .menuIndicator(.hidden)
                    .controlSize(.small)
                    .help("More notification actions")
                    .accessibilityLabel("More notification actions")
                }
                Spacer(minLength: 0)
            }
        }
    }
}

private struct NotificationAppIconView: View {
    let appName: String
    let iconPath: String?
    let payloadHash: String?

    @State private var image: NSImage?

    private var cacheKey: String? {
        KCDNotificationPresentation.iconCacheKey(payloadHash: payloadHash, iconPath: iconPath)
    }

    // Include the path so an icon-update event retries loading even though the
    // content-hash cache key did not change.
    private var loadKey: String {
        "\(cacheKey ?? "")|\(iconPath ?? "")"
    }

    private var monogram: String {
        KCDNotificationPresentation.monogram(appName: appName)
    }

    var body: some View {
        Group {
            if let image {
                Image(nsImage: image)
                    .resizable()
                    .scaledToFill()
            } else if monogram == "?" {
                Image(systemName: "bell.badge.fill")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(.secondary)
            } else {
                Text(monogram)
                    .font(.system(size: 13, weight: .semibold, design: .rounded))
                    .foregroundStyle(.secondary)
            }
        }
        .frame(width: 28, height: 28)
        .background(Color.primary.opacity(0.07), in: RoundedRectangle(cornerRadius: 7, style: .continuous))
        .clipShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
        .task(id: loadKey) {
            await load()
        }
        .accessibilityElement()
        .accessibilityLabel(appName.isEmpty ? "Notification icon" : "App icon for \(appName)")
    }

    private func load() async {
        image = nil
        guard let key = cacheKey else { return }
        if let cached = await NotificationIconCache.shared.image(for: key) {
            image = cached
            return
        }
        guard let iconPath else { return }
        NSLog("KCDBar: loading notification icon")
        guard let url = validatedURL(iconPath) else {
            NSLog("KCDBar: notification icon path is unavailable or invalid")
            return
        }
        let data = await Task.detached(priority: .utility) {
            try? Data(contentsOf: url)
        }.value
        guard !Task.isCancelled else { return }
        guard let data, let loaded = NSImage(data: data) else {
            NSLog("KCDBar: notification icon data could not be decoded")
            return
        }
        await NotificationIconCache.shared.store(loaded, for: key)
        image = loaded
    }

    private func validatedURL(_ path: String) -> URL? {
        guard !path.isEmpty else { return nil }
        let url = URL(fileURLWithPath: path)
        guard url.isFileURL else { return nil }
        guard let values = try? url.resourceValues(forKeys: [.fileSizeKey, .isRegularFileKey]),
              values.isRegularFile == true,
              let size = values.fileSize, size > 0, size <= 1_048_576 else {
            return nil
        }
        return url
    }
}

@MainActor
private final class NotificationIconCache {
    static let shared = NotificationIconCache()

    private let cache = NSCache<NSString, NSImage>()

    private init() {
        cache.countLimit = 64
    }

    func image(for key: String) -> NSImage? {
        cache.object(forKey: key as NSString)
    }

    func store(_ image: NSImage, for key: String) {
        cache.setObject(image, forKey: key as NSString)
    }
}
