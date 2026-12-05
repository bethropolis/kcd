import Foundation
import Observation
import KCDKit

@MainActor
@Observable
final class PairingController {
    private let client: IPCClient
    private let deviceStore: DeviceStore

    private(set) var isDiscovering = false
    private(set) var busyDeviceID: String?
    private(set) var error: String?

    init(client: IPCClient, deviceStore: DeviceStore) {
        self.client = client
        self.deviceStore = deviceStore
    }

    func setDiscovering(_ enabled: Bool) {
        error = nil
        Task {
            do {
                let response = try await client.call(enabled ? "broadcast_start" : "broadcast_stop")
                guard response.ok else {
                    throw IPCClientError.daemon(response.error ?? "discovery request failed", code: response.code)
                }
                isDiscovering = enabled
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    func requestPairing(deviceID: String) {
        perform(deviceID: deviceID) {
            let verificationKey = try await self.client.pair(deviceID: deviceID)
            self.deviceStore.pairingStarted(deviceID: deviceID, verificationKey: verificationKey)
        }
    }

    func accept(deviceID: String, completion: ((Result<Void, Error>) -> Void)? = nil) {
        perform(deviceID: deviceID, completion: completion) {
            _ = try await self.client.pair(deviceID: deviceID)
            self.deviceStore.pairingAccepted(deviceID: deviceID)
        }
    }

    func refuse(deviceID: String, completion: ((Result<Void, Error>) -> Void)? = nil) {
        perform(deviceID: deviceID, completion: completion) {
            _ = try await self.client.pair(deviceID: deviceID, reject: true)
            self.deviceStore.pairingRefused(deviceID: deviceID)
        }
    }

    func unpair(deviceID: String) {
        perform(deviceID: deviceID) {
            try await self.client.deviceAction("unpair", deviceID: deviceID)
            self.deviceStore.pairingRefused(deviceID: deviceID)
        }
    }

    private func perform(deviceID: String,
                         completion: ((Result<Void, Error>) -> Void)? = nil,
                         operation: @escaping () async throws -> Void) {
        guard busyDeviceID == nil else {
            completion?(.failure(PairingControllerError.busy))
            return
        }
        error = nil
        busyDeviceID = deviceID
        Task {
            do {
                try await operation()
                busyDeviceID = nil
                completion?(.success(()))
            } catch {
                self.error = error.localizedDescription
                busyDeviceID = nil
                completion?(.failure(error))
            }
        }
    }
}

private enum PairingControllerError: LocalizedError {
    case busy

    var errorDescription: String? {
        "Another pairing action is already in progress."
    }
}
