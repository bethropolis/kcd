import Foundation
import Observation
import KCDKit

@MainActor
@Observable
final class QuickActionsController {
    private let client: IPCClient
    private let deviceStore: DeviceStore
    private var queuedFiles: [(deviceID: String, url: URL, holdsSecurityScope: Bool, deleteAfterSuccess: Bool)] = []
    private var activeTransfer: KCDFileTransfer?
    private var activeURL: URL?
    private var holdsSecurityScope = false
    private var deleteActiveFileAfterSuccess = false
    private var volumeTarget: (deviceID: String, player: String, volume: Int)?
    private var volumeTask: Task<Void, Never>?

    private(set) var isPerformingAction = false
    private(set) var message: String?
    private(set) var error: String?
    var isBusy: Bool { isPerformingAction || activeTransfer != nil }

    init(client: IPCClient, deviceStore: DeviceStore) {
        self.client = client
        self.deviceStore = deviceStore
    }

    func perform(_ command: String, deviceID: String, successMessage: String) {
        guard !isPerformingAction, activeTransfer == nil else { return }
        message = nil
        error = nil
        isPerformingAction = true
        Task {
            defer { isPerformingAction = false }
            do {
                try await client.deviceAction(command, deviceID: deviceID)
                message = successMessage
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func performMediaAction(deviceID: String, player: String, action: String) {
        _ = performMediaRequest(deviceID: deviceID, player: player, action: action, setPosition: nil)
    }

    @discardableResult
    func seekMedia(deviceID: String, player: String, position: Int64) -> Bool {
        performMediaRequest(deviceID: deviceID, player: player, action: nil, setPosition: position)
    }

    func setMediaVolume(deviceID: String, player: String, volume: Int) {
        error = nil
        volumeTarget = (deviceID: deviceID, player: player, volume: min(100, max(0, volume)))
        guard volumeTask == nil else { return }
        volumeTask = Task { @MainActor in
            defer { volumeTask = nil }
            while let target = volumeTarget {
                volumeTarget = nil
                do {
                    try await client.mprisAction(deviceID: target.deviceID, player: target.player,
                                                 volume: target.volume)
                } catch {
                    self.error = error.localizedDescription
                }
            }
        }
    }

    func sendFiles(_ urls: [URL], to deviceID: String) {
        guard !urls.isEmpty else { return }
        message = nil
        error = nil
        enqueueFiles(urls, to: deviceID, deleteAfterSuccess: false)
    }

    func captureScreenshot(to deviceID: String) {
        guard !isPerformingAction, activeTransfer == nil else { return }
        message = nil
        error = nil
        isPerformingAction = true
        let url = FileManager.default.temporaryDirectory
            .appendingPathComponent("kcd-screenshot-\(UUID().uuidString).png")
        Task {
            defer { isPerformingAction = false }
            do {
                try await captureScreenshot(at: url)
                let values = try? FileManager.default.attributesOfItem(atPath: url.path)
                guard (values?[.size] as? NSNumber)?.intValue ?? 0 > 0 else {
                    try? FileManager.default.removeItem(at: url)
                    message = "Screenshot cancelled"
                    return
                }
                enqueueFiles([url], to: deviceID, deleteAfterSuccess: true)
            } catch {
                try? FileManager.default.removeItem(at: url)
                self.error = "Could not capture screenshot: \(error.localizedDescription)"
            }
        }
    }

    func toggleSFTP(deviceID: String, mounted: Bool) {
        guard !isPerformingAction, activeTransfer == nil else { return }
        message = nil
        error = nil
        isPerformingAction = true
        Task {
            defer { isPerformingAction = false }
            do {
                if mounted {
                    try await client.unmountSFTP(deviceID: deviceID)
                    message = "Phone storage unmounted"
                } else {
                    let mountPath = try await client.mountSFTP(deviceID: deviceID)
                    message = "Phone storage mounted at \(mountPath)"
                }
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func enqueueFiles(_ urls: [URL], to deviceID: String, deleteAfterSuccess: Bool) {
        let files = urls.filter(\.isFileURL).map {
            (deviceID: deviceID, url: $0,
             holdsSecurityScope: $0.startAccessingSecurityScopedResource(),
             deleteAfterSuccess: deleteAfterSuccess)
        }
        guard !files.isEmpty else {
            error = "Choose a local file to send."
            return
        }
        queuedFiles.append(contentsOf: files)
        if activeTransfer == nil { sendNextFile() }
    }

    func reportError(_ message: String) {
        error = message
    }

    func clearFeedback() {
        message = nil
        error = nil
    }

    func handleShareEvent(_ event: KCDIPCEvent) {
        guard event.knownType == .shareComplete,
              let activeTransfer,
              activeTransfer.deviceID == event.deviceId,
              let payload = try? event.decodePayload(ShareCompleteEvent.self),
              payload.file == activeTransfer.file else { return }
        if payload.success == true {
            message = "Sent \(activeTransfer.file)"
            if deleteActiveFileAfterSuccess, let activeURL {
                try? FileManager.default.removeItem(at: activeURL)
            }
        } else if payload.success == false {
            let failure = payload.error ?? "Could not send \(activeTransfer.file)"
            error = deleteActiveFileAfterSuccess && activeURL != nil
                ? "\(failure). Screenshot kept at \(activeURL!.path)"
                : failure
        }
        releaseActiveFile()
        sendNextFile()
    }

    private func sendNextFile() {
        guard activeTransfer == nil, !queuedFiles.isEmpty else { return }
        let entry = queuedFiles.removeFirst()
        let transfer = KCDFileTransfer(deviceID: entry.deviceID, file: entry.url.lastPathComponent, direction: .sent)
        activeTransfer = transfer
        activeURL = entry.url
        holdsSecurityScope = entry.holdsSecurityScope
        deleteActiveFileAfterSuccess = entry.deleteAfterSuccess
        deviceStore.transferStarted(transfer)

        Task {
            do {
                try await client.shareFile(deviceID: entry.deviceID, fileURL: entry.url)
                if activeTransfer?.id == transfer.id {
                    message = "Sending \(entry.url.lastPathComponent)…"
                }
            } catch {
                deviceStore.transferFailed(id: transfer.id, error: error.localizedDescription)
                self.error = entry.deleteAfterSuccess
                    ? "\(error.localizedDescription). Screenshot kept at \(entry.url.path)"
                    : error.localizedDescription
                releaseActiveFile()
                sendNextFile()
            }
        }
    }

    @discardableResult
    private func performMediaRequest(deviceID: String, player: String, action: String?, setPosition: Int64?) -> Bool {
        guard !isPerformingAction, activeTransfer == nil else { return false }
        message = nil
        error = nil
        isPerformingAction = true
        Task {
            defer { isPerformingAction = false }
            do {
                try await client.mprisAction(deviceID: deviceID, player: player, action: action, setPosition: setPosition)
            } catch {
                self.error = error.localizedDescription
            }
        }
        return true
    }

    private func releaseActiveFile() {
        if holdsSecurityScope { activeURL?.stopAccessingSecurityScopedResource() }
        holdsSecurityScope = false
        deleteActiveFileAfterSuccess = false
        activeURL = nil
        activeTransfer = nil
    }

    private func captureScreenshot(at url: URL) async throws {
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
        process.arguments = ["-i", url.path]
        try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
            process.terminationHandler = { process in
                if process.terminationStatus == 0 {
                    continuation.resume()
                } else {
                    continuation.resume(throwing: ScreenshotCaptureError(status: process.terminationStatus))
                }
            }
            do {
                try process.run()
            } catch {
                continuation.resume(throwing: error)
            }
        }
    }
}

private struct ScreenshotCaptureError: LocalizedError {
    let status: Int32

    var errorDescription: String? { "screencapture exited with status \(status)" }
}

private struct ShareCompleteEvent: Decodable {
    let file: String?
    let success: Bool?
    let error: String?
}
