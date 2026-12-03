import Foundation
import Observation
import KCDKit

@MainActor
@Observable
final class DaemonControl {
    private(set) var installation: KCDInstallationState
    private(set) var isStarting = false
    private(set) var isStopping = false
    private(set) var isServiceLoaded: Bool?
    var startError: String?

    var isChangingService: Bool { isStarting || isStopping }

    private let homeDirectory: URL
    private let fileManager: FileManager
    private let label = "io.github.bethropolis.kcd"

    init(homeDirectory: URL = FileManager.default.homeDirectoryForCurrentUser,
         fileManager: FileManager = .default) {
        self.homeDirectory = homeDirectory
        self.fileManager = fileManager
        installation = Self.detectInstallation(homeDirectory: homeDirectory, fileManager: fileManager)
    }

    func start() async {
        refreshInstallation()
        guard case .ready = installation, !isChangingService else { return }
        isStarting = true
        startError = nil
        defer { isStarting = false }

        let agentURL = homeDirectory.appending(path: "Library/LaunchAgents/io.github.bethropolis.kcd.plist")
        let domain = "gui/\(getuid())"
        let service = "\(domain)/\(label)"
        do {
            let loaded = try await launchctl(["print", service], acceptFailure: true)
            if loaded.status == 0 {
                let result = try await launchctl(["kickstart", "-k", service])
                guard result.status == 0 else { throw DaemonControlError.launchctl(result.message) }
            } else {
                let result = try await launchctl(["bootstrap", domain, agentURL.path])
                guard result.status == 0 else { throw DaemonControlError.launchctl(result.message) }
            }
            isServiceLoaded = true
        } catch {
            startError = error.localizedDescription
        }
    }

    func refreshInstallation() {
        installation = Self.detectInstallation(homeDirectory: homeDirectory, fileManager: fileManager)
    }

    func refreshServiceStatus() async {
        guard case .ready = installation else {
            isServiceLoaded = false
            return
        }
        let service = "gui/\(getuid())/\(label)"
        do {
            let result = try await launchctl(["print", service], acceptFailure: true)
            isServiceLoaded = result.status == 0
        } catch {
            startError = error.localizedDescription
        }
    }

    func stop() async {
        guard case .ready = installation, !isChangingService else { return }
        isStopping = true
        startError = nil
        defer { isStopping = false }

        let service = "gui/\(getuid())/\(label)"
        do {
            let loaded = try await launchctl(["print", service], acceptFailure: true)
            guard loaded.status == 0 else {
                isServiceLoaded = false
                return
            }
            let result = try await launchctl(["bootout", service])
            guard result.status == 0 else { throw DaemonControlError.launchctl(result.message) }
            isServiceLoaded = false
        } catch {
            startError = error.localizedDescription
        }
    }

    private static func detectInstallation(homeDirectory: URL, fileManager: FileManager) -> KCDInstallationState {
        let agentURL = homeDirectory.appending(path: "Library/LaunchAgents/io.github.bethropolis.kcd.plist")
        guard fileManager.fileExists(atPath: agentURL.path) else {
            let candidates = [
                "/opt/homebrew/bin/kcd",
                "/usr/local/bin/kcd",
                homeDirectory.appending(path: ".local/bin/kcd").path,
            ]
            return candidates.contains(where: fileManager.isExecutableFile(atPath:)) ? .launchAgentMissing : .notInstalled
        }

        guard let data = try? Data(contentsOf: agentURL),
              let plist = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
              let arguments = plist["ProgramArguments"] as? [String],
              let binary = arguments.first,
              fileManager.isExecutableFile(atPath: binary) else {
            return .binaryMissing
        }
        return .ready
    }

    private func launchctl(_ arguments: [String], acceptFailure: Bool = false) async throws -> LaunchResult {
        let process = Process()
        let errors = Pipe()
        process.executableURL = URL(fileURLWithPath: "/bin/launchctl")
        process.arguments = arguments
        process.standardOutput = FileHandle.nullDevice
        process.standardError = errors
        let status = try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Int32, Error>) in
            process.terminationHandler = { process in continuation.resume(returning: process.terminationStatus) }
            do {
                try process.run()
            } catch {
                continuation.resume(throwing: error)
            }
        }
        let message = String(decoding: errors.fileHandleForReading.readDataToEndOfFile(), as: UTF8.self)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if status != 0 && !acceptFailure {
            return LaunchResult(status: status, message: message.isEmpty ? "launchctl exited with status \(status)" : message)
        }
        return LaunchResult(status: status, message: message)
    }
}

private struct LaunchResult {
    let status: Int32
    let message: String
}

private enum DaemonControlError: LocalizedError {
    case launchctl(String)

    var errorDescription: String? {
        switch self {
        case .launchctl(let message): return message
        }
    }
}
