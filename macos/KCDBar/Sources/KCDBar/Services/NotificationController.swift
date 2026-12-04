import Foundation
import Combine
import UserNotifications
import KCDKit

@MainActor
final class NotificationController: NSObject, ObservableObject, @preconcurrency UNUserNotificationCenterDelegate {
    private let client: IPCClient
    private let store: DeviceStore
    private var center: UNUserNotificationCenter? {
        guard Bundle.main.bundleIdentifier != nil else { return nil }
        return UNUserNotificationCenter.current()
    }
    private var didConfigureCenter = false
    private let replyCategory = "KCD_REMOTE_NOTIFICATION_REPLY"
    private let plainCategory = "KCD_REMOTE_NOTIFICATION"
    private let replyAction = "KCD_REPLY"
    private let dismissAction = "KCD_DISMISS"
    @Published private(set) var error: String?

    init(client: IPCClient, store: DeviceStore) {
        self.client = client
        self.store = store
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
            if payload.iconUpdate { return }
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
            Task { await post(item) }
        case .notificationCanceled:
            guard let payload = try? event.decodePayload(NotificationCanceledPayload.self) else { return }
            configuredCenter()?.removeDeliveredNotifications(withIdentifiers: [identifier(deviceID: deviceID, notificationID: payload.id)])
        default:
            break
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
        guard let deviceID = info["deviceId"] as? String,
              let notificationID = info["notificationId"] as? String else {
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

    private func post(_ item: KCDRemoteNotification) async {
        guard let center = configuredCenter() else { return }
        let settings = await center.notificationSettings()
        let status = settings.authorizationStatus
        var authorized = status == .authorized || status == .provisional
        if status == .notDetermined {
            authorized = (try? await center.requestAuthorization(options: [.alert, .sound])) ?? false
        }
        guard authorized else { return }

        let content = UNMutableNotificationContent()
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
        try? await center.add(request)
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
