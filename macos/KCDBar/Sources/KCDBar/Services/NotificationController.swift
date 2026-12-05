import AppKit
import Foundation
import Combine
import UserNotifications
import KCDKit

@MainActor
final class NotificationController: NSObject, ObservableObject, @preconcurrency UNUserNotificationCenterDelegate {
    private let client: IPCClient
    private let store: DeviceStore
    private let pairing: PairingController
    private var center: UNUserNotificationCenter? {
        guard Bundle.main.bundleIdentifier != nil else { return nil }
        return UNUserNotificationCenter.current()
    }
    private var didConfigureCenter = false
    private let replyCategory = "KCD_REMOTE_NOTIFICATION_REPLY"
    private let plainCategory = "KCD_REMOTE_NOTIFICATION"
    private let pairingCategory = "KCD_PAIRING_REQUEST"
    private let replyAction = "KCD_REPLY"
    private let dismissAction = "KCD_DISMISS"
    private var postedPairingNotifications: [String: KCDPairingNotification] = [:]
    /// Opens the existing in-panel pairing controls for the default tap.
    var onOpenPanel: (() -> Void)?
    @Published private(set) var error: String?

    init(client: IPCClient, store: DeviceStore, pairing: PairingController) {
        self.client = client
        self.store = store
        self.pairing = pairing
        super.init()
    }

    private func configuredCenter() -> UNUserNotificationCenter? {
        guard let center else { return nil }
        guard !didConfigureCenter else { return center }
        didConfigureCenter = true
        center.delegate = self
        center.setNotificationCategories([
            UNNotificationCategory(identifier: replyCategory, actions: [
                UNTextInputNotificationAction(identifier: replyAction, title: "Reply", options: [],
                                              textInputButtonTitle: "Send", textInputPlaceholder: "Message"),
                UNNotificationAction(identifier: dismissAction, title: "Dismiss", options: [.destructive]),
            ], intentIdentifiers: []),
            UNNotificationCategory(identifier: plainCategory, actions: [
                UNNotificationAction(identifier: dismissAction, title: "Dismiss", options: [.destructive]),
            ], intentIdentifiers: []),
            UNNotificationCategory(identifier: pairingCategory, actions: [
                UNNotificationAction(identifier: KCDPairingNotificationAction.accept.rawValue,
                                     title: "Accept", options: []),
                UNNotificationAction(identifier: KCDPairingNotificationAction.deny.rawValue,
                                     title: "Deny", options: [.destructive]),
            ], intentIdentifiers: []),
        ])
        return center
    }

    func handle(_ event: KCDIPCEvent) {
        guard let deviceID = event.deviceId else { return }
        switch event.knownType {
        case .notification:
            guard let payload = try? event.decodePayload(KCDNotificationPayload.self), !payload.id.isEmpty else { return }
            // The daemon follows a notification with an icon-only event. The
            // store already replaced the card; do not re-alert Notification
            // Center for the same message.
            if payload.iconUpdate {
                NSLog("KCDBar: notification icon update received")
                return
            }
            let item = KCDRemoteNotification(
                deviceID: deviceID, notificationID: payload.id, appName: payload.appName,
                title: payload.title, text: payload.text, ticker: payload.ticker,
                groupName: payload.groupName, actions: payload.actions,
                conversation: payload.conversation, silent: payload.silent,
                requestReplyId: payload.requestReplyId,
                receivedAt: KCDEventTimestamp.date(from: event.timestamp),
                payloadHash: payload.payloadHash,
                appIconPath: payload.iconPath
            )
            guard !item.silent else { return }
            Task { await postWhenIconReady(item) }
        case .notificationCanceled:
            guard let payload = try? event.decodePayload(NotificationCanceledPayload.self) else { return }
            configuredCenter()?.removeDeliveredNotifications(withIdentifiers: [identifier(deviceID: deviceID, notificationID: payload.id)])
        default:
            break
        }
    }

    /// Reconciles delivered pairing notifications with the pending incoming
    /// requests in the store. Called after every state commit so timeout,
    /// disconnect, accept, reject, and device removal all clean up the card.
    func reconcilePairingNotifications() {
        guard let center = configuredCenter() else { return }
        let pending = KCDPairingNotificationPolicy.pending(in: store.state)
        let current = Dictionary(uniqueKeysWithValues: pending.map { ($0.deviceID, $0) })

        let stale = postedPairingNotifications.keys.filter { current[$0] == nil }
        for deviceID in stale {
            guard let posted = postedPairingNotifications.removeValue(forKey: deviceID) else { continue }
            center.removeDeliveredNotifications(withIdentifiers: [posted.identifier])
        }
        for notification in pending {
            let deviceID = notification.deviceID
            guard postedPairingNotifications[deviceID] != notification else { continue }
            // A changed code or name must replace the delivered card; the
            // stable identifier keeps it to one notification per device.
            if postedPairingNotifications[deviceID] != nil {
                center.removeDeliveredNotifications(withIdentifiers: [notification.identifier])
            }
            postedPairingNotifications[deviceID] = notification
            Task { await postPairing(notification) }
        }
    }

    private func postPairing(_ item: KCDPairingNotification) async {
        guard let center = configuredCenter() else { return }
        guard postedPairingNotifications[item.deviceID] == item,
              KCDPairingNotificationPolicy.isCurrent(item, in: store.state) else {
            return
        }
        guard await ensureAuthorized(center) else {
            // Permission is denied or still undecided. Forget the optimistic
            // record so a later authorized state commit can post it.
            postedPairingNotifications.removeValue(forKey: item.deviceID)
            return
        }
        // Authorization may take long enough for the request to be decided,
        // replaced, or removed. Never deliver a card for stale state.
        guard postedPairingNotifications[item.deviceID] == item,
              KCDPairingNotificationPolicy.isCurrent(item, in: store.state) else {
            return
        }
        let content = UNMutableNotificationContent()
        content.title = item.title
        content.subtitle = item.deviceName
        content.body = item.body
        content.sound = .default
        content.categoryIdentifier = pairingCategory
        content.threadIdentifier = item.identifier
        content.userInfo = [
            "kind": "pairing",
            "deviceId": item.deviceID,
            "verificationKey": item.verificationKey,
        ]
        let request = UNNotificationRequest(identifier: item.identifier, content: content, trigger: nil)
        // Same identifier as a previous process, so replace rather than stack
        // after a relaunch or a code refresh.
        center.removeDeliveredNotifications(withIdentifiers: [item.identifier])
        do {
            try await center.add(request)
        } catch {
            // Let a later state commit retry instead of leaving the request
            // marked as posted when no card was delivered.
            postedPairingNotifications.removeValue(forKey: item.deviceID)
        }
    }

    func dismiss(_ notification: KCDRemoteNotification) async throws {
        do {
            error = nil
            try await client.notificationDismiss(deviceID: notification.deviceID, notificationID: notification.notificationID)
            configuredCenter()?.removeDeliveredNotifications(withIdentifiers: [identifier(deviceID: notification.deviceID, notificationID: notification.notificationID)])
        } catch let failure {
            error = failure.localizedDescription
            throw failure
        }
    }

    func reply(_ notification: KCDRemoteNotification, message: String) async throws {
        guard let replyID = notification.requestReplyId else {
            throw NotificationReplyError.unsupported
        }
        error = nil
        try await client.notificationReply(deviceID: notification.deviceID, replyID: replyID, message: message)
    }

    func perform(_ notification: KCDRemoteNotification, action: String) {
        Task {
            do { error = nil; try await client.notificationAction(deviceID: notification.deviceID, notificationID: notification.notificationID, action: action) }
            catch let failure { error = failure.localizedDescription }
        }
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter,
                                willPresent notification: UNNotification,
                                withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        completionHandler([.banner, .sound])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter,
                                didReceive response: UNNotificationResponse,
                                withCompletionHandler completionHandler: @escaping () -> Void) {
        let info = response.notification.request.content.userInfo
        guard let deviceID = info["deviceId"] as? String else {
            completionHandler()
            return
        }
        if info["kind"] as? String == "pairing" {
            Task { @MainActor in
                self.handlePairingResponse(response, deviceID: deviceID, info: info,
                                           completionHandler: completionHandler)
            }
            return
        }
        guard let notificationID = info["notificationId"] as? String else {
            completionHandler()
            return
        }
        let replyID = info["replyId"] as? String
        let text = (response as? UNTextInputNotificationResponse)?.userText
        let actionID = response.actionIdentifier
        Task { @MainActor in
            defer { completionHandler() }
            guard self.store.state.notifications.contains(where: {
                $0.deviceID == deviceID && $0.notificationID == notificationID
            }) else { return }
            do {
                if actionID == self.dismissAction {
                    try await self.client.notificationDismiss(deviceID: deviceID, notificationID: notificationID)
                    center.removeDeliveredNotifications(withIdentifiers: [self.identifier(deviceID: deviceID, notificationID: notificationID)])
                } else if actionID == self.replyAction, let replyID, let text {
                    try await self.client.notificationReply(deviceID: deviceID, replyID: replyID, message: text)
                }
            } catch let failure { self.error = failure.localizedDescription }
        }
    }

    private func handlePairingResponse(_ response: UNNotificationResponse, deviceID: String,
                                       info: [AnyHashable: Any],
                                       completionHandler: @escaping () -> Void) {
        if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            onOpenPanel?()
            completionHandler()
            return
        }
        guard let action = KCDPairingNotificationAction(rawValue: response.actionIdentifier) else {
            completionHandler()
            return
        }
        // A notification action can launch the app cold. Wait for the initial
        // snapshot before deciding that a request expired or changed; acting on
        // an empty store would reject every valid cold-start action.
        Task { @MainActor in
            guard await self.waitForInitialSnapshot() else {
                self.onOpenPanel?()
                completionHandler()
                return
            }
            let currentName = self.store.state.devices[deviceID]?.name ?? ""
            let notification = KCDPairingNotification(
                deviceID: deviceID,
                deviceName: currentName,
                verificationKey: info["verificationKey"] as? String ?? ""
            )
            // An old action must not accept/reject a newer request or one that
            // already expired, was accepted, or went offline.
            guard KCDPairingNotificationPolicy.isCurrent(notification, in: self.store.state) else {
                self.configuredCenter()?.removeDeliveredNotifications(withIdentifiers: [notification.identifier])
                self.postedPairingNotifications.removeValue(forKey: deviceID)
                self.reconcilePairingNotifications()
                completionHandler()
                return
            }
            let completion: (Result<Void, Error>) -> Void = { [weak self] result in
                guard let self else {
                    completionHandler()
                    return
                }
                switch result {
                case .success:
                    self.postedPairingNotifications.removeValue(forKey: deviceID)
                    self.configuredCenter()?.removeDeliveredNotifications(withIdentifiers: [notification.identifier])
                    self.reconcilePairingNotifications()
                case .failure:
                    // The request is still pending; let reconcile offer the
                    // current card again while PairingController retains the
                    // error for the panel. If another pairing action owns the
                    // busy guard, leave its outcome to settle first.
                    self.postedPairingNotifications.removeValue(forKey: deviceID)
                    if self.pairing.busyDeviceID == nil {
                        self.reconcilePairingNotifications()
                    }
                }
                completionHandler()
            }
            switch action {
            case .accept:
                self.pairing.accept(deviceID: deviceID, completion: completion)
            case .deny:
                self.pairing.refuse(deviceID: deviceID, completion: completion)
            }
        }
    }

    private func waitForInitialSnapshot() async -> Bool {
        if store.hasReceivedSnapshot { return true }
        let deadline = Date().addingTimeInterval(3)
        while !store.hasReceivedSnapshot && Date() < deadline && !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(50))
        }
        return store.hasReceivedSnapshot
    }

    private func ensureAuthorized(_ center: UNUserNotificationCenter) async -> Bool {
        let settings = await center.notificationSettings()
        switch settings.authorizationStatus {
        case .authorized, .provisional:
            return true
        case .notDetermined:
            // The system coalesces concurrent authorization requests; denied
            // users are never prompted again because the status is no longer
            // notDetermined.
            return (try? await center.requestAuthorization(options: [.alert, .sound])) ?? false
        default:
            return false
        }
    }

    /// A native banner is posted only once. When the phone declared an icon but
    /// the asynchronous fetch has not finished yet, wait briefly so the
    /// notification attachment can include the source app image. The card
    /// itself is already visible; this delay applies only to the native banner.
    private func postWhenIconReady(_ item: KCDRemoteNotification) async {
        var item = item
        if item.appIconPath == nil, item.payloadHash != nil {
            let deadline = Date().addingTimeInterval(2)
            while item.appIconPath == nil && Date() < deadline && !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(40))
                guard let updated = store.state.notifications.first(where: { $0.id == item.id }) else {
                    return
                }
                item = updated
            }
        }
        guard store.state.notifications.contains(where: { $0.id == item.id }) else { return }
        await post(item)
    }

    private func notificationAttachment(
        for item: KCDRemoteNotification
    ) -> (attachment: UNNotificationAttachment, isFallback: Bool)? {
        if let iconPath = item.appIconPath,
           let source = KCDNotificationAttachmentPolicy.sourceImageURL(iconPath) {
            logSourceImageMetadata(source)
            if let copied = copiedAttachmentURL(from: source),
               let attachment = makeAttachment(url: copied) {
                return (attachment, false)
            }
            NSLog("KCDBar: native source-image attachment could not be prepared")
        } else {
            NSLog("KCDBar: native notification has no usable source image")
        }

        // Explicitly requested deterministic fallback for genuinely missing or
        // unusable source data. This is never reported as authentic delivery.
        if let fallback = fallbackIconURL(appName: item.appName),
           let attachment = makeAttachment(url: fallback) {
            return (attachment, true)
        }
        return nil
    }

    /// Logs decode metadata only; the cache path and notification text stay out
    /// of the log because the path embeds the user's home directory.
    private func logSourceImageMetadata(_ url: URL) {
        guard let image = NSImage(contentsOf: url),
              let representation = image.representations.first else {
            NSLog("KCDBar: native source image failed to decode")
            return
        }
        NSLog("KCDBar: native source image pixels \(representation.pixelsWide)x\(representation.pixelsHigh)")
    }

    private func makeAttachment(url: URL) -> UNNotificationAttachment? {
        do {
            return try UNNotificationAttachment(
                identifier: "kcd-icon",
                url: url,
                options: [UNNotificationAttachmentOptionsTypeHintKey: "public.png"]
            )
        } catch {
            NSLog("KCDBar: native notification attachment failed: \(error.localizedDescription)")
            return nil
        }
    }

    /// Copy the daemon cache into an app-owned file so notification delivery
    /// and daemon cache cleanup cannot race over ownership.
    private func copiedAttachmentURL(from source: URL) -> URL? {
        let destination = FileManager.default.temporaryDirectory
            .appendingPathComponent("kcd-native-icon-\(UUID().uuidString).png")
        do {
            try FileManager.default.copyItem(at: source, to: destination)
            return destination
        } catch {
            NSLog("KCDBar: native source-image copy failed: \(error.localizedDescription)")
            return nil
        }
    }

    private func fallbackIconURL(appName: String) -> URL? {
        let size = NSSize(width: 96, height: 96)
        let image = NSImage(size: size)
        image.lockFocus()

        NSColor(calibratedWhite: 0.34, alpha: 1).setFill()
        NSBezierPath(roundedRect: NSRect(origin: .zero, size: size),
                     xRadius: 20, yRadius: 20).fill()

        let letter = KCDNotificationPresentation.monogram(appName: appName)
        let text = NSAttributedString(string: letter, attributes: [
            .font: NSFont.systemFont(ofSize: 48, weight: .semibold),
            .foregroundColor: NSColor.white,
        ])
        let textSize = text.size()
        text.draw(at: NSPoint(x: (size.width - textSize.width) / 2,
                              y: (size.height - textSize.height) / 2))
        image.unlockFocus()

        guard let tiff = image.tiffRepresentation,
              let representation = NSBitmapImageRep(data: tiff),
              let data = representation.representation(using: .png, properties: [:]) else {
            return nil
        }
        let url = FileManager.default.temporaryDirectory
            .appendingPathComponent("kcd-notification-fallback-\(UUID().uuidString).png")
        do {
            try data.write(to: url, options: .atomic)
            return url
        } catch {
            NSLog("KCDBar: native fallback-image write failed: \(error.localizedDescription)")
            return nil
        }
    }

    private func post(_ item: KCDRemoteNotification) async {
        guard let center = configuredCenter(), await ensureAuthorized(center) else { return }

        let content = UNMutableNotificationContent()
        if let attachment = notificationAttachment(for: item) {
            content.attachments = [attachment.attachment]
            NSLog("KCDBar: native notification attachment created (fallback=\(attachment.isFallback))")
        } else {
            NSLog("KCDBar: native notification attachment unavailable")
        }
        content.title = item.title.isEmpty ? item.appName : item.title
        content.subtitle = item.title.isEmpty ? "" : item.appName
        content.body = item.text.isEmpty ? (item.ticker ?? "") : item.text
        content.sound = .default
        content.categoryIdentifier = item.requestReplyId == nil ? plainCategory : replyCategory
        content.threadIdentifier = item.deviceID
        content.userInfo = ["deviceId": item.deviceID, "notificationId": item.notificationID]
        if let replyID = item.requestReplyId { content.userInfo["replyId"] = replyID }
        let request = UNNotificationRequest(
            identifier: identifier(deviceID: item.deviceID, notificationID: item.notificationID),
            content: content,
            trigger: nil
        )
        do {
            try await center.add(request)
            center.getDeliveredNotifications { delivered in
                let match = delivered.first { $0.request.identifier == request.identifier }
                NSLog("KCDBar: delivered native notification attachments \(match?.request.content.attachments.count ?? -1)")
            }
        } catch {
            NSLog("KCDBar: native notification delivery failed: \(error.localizedDescription)")
        }
    }

    private func identifier(deviceID: String, notificationID: String) -> String {
        "kcd.\(deviceID).\(notificationID)"
    }
}

private struct NotificationCanceledPayload: Decodable {
    let id: String
}

private enum NotificationReplyError: LocalizedError {
    case unsupported

    var errorDescription: String? {
        "This notification does not support replies."
    }
}
