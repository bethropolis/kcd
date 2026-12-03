import Foundation
import Combine
import KCDKit
import ServiceManagement

@MainActor
final class KCDBarPreferences: ObservableObject {
    private let defaults: UserDefaults

    @Published var launchAtLoginEnabled = false
    @Published var launchAtLoginNeedsApproval = false
    @Published var launchAtLoginError: String?
    @Published var showInMenuBar: Bool {
        didSet { defaults.set(showInMenuBar, forKey: Key.showInMenuBar) }
    }
    @Published var showBatteryPercentage: Bool {
        didSet { defaults.set(showBatteryPercentage, forKey: Key.showBatteryPercentage) }
    }
    @Published var showPlaybackAnimation: Bool {
        didSet { defaults.set(showPlaybackAnimation, forKey: Key.showPlaybackAnimation) }
    }
    @Published private(set) var socketPath = ""
    @Published private(set) var socketPathError: String?

    var resolvedSocketPath: String {
        guard !socketPath.isEmpty else { return IPCClient.defaultSocketPath() }
        return (socketPath as NSString).expandingTildeInPath
    }

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        showInMenuBar = defaults.object(forKey: Key.showInMenuBar) as? Bool ?? true
        showBatteryPercentage = defaults.object(forKey: Key.showBatteryPercentage) as? Bool ?? true
        showPlaybackAnimation = defaults.object(forKey: Key.showPlaybackAnimation) as? Bool ?? true
        socketPath = defaults.string(forKey: Key.socketPath) ?? ""
        refreshLaunchAtLoginStatus()
    }

    func setLaunchAtLogin(_ enabled: Bool) {
        launchAtLoginError = nil
        do {
            if enabled {
                try SMAppService.mainApp.register()
            } else {
                try SMAppService.mainApp.unregister()
            }
        } catch {
            launchAtLoginError = error.localizedDescription
        }
        refreshLaunchAtLoginStatus()
    }

    func refreshLaunchAtLoginStatus() {
        let service = SMAppService.mainApp
        launchAtLoginEnabled = service.status == .enabled
        launchAtLoginNeedsApproval = service.status == .requiresApproval
    }

    @discardableResult
    func setSocketPath(_ value: String) -> Bool {
        socketPathError = nil
        let trimmed = value.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else {
            socketPath = ""
            defaults.removeObject(forKey: Key.socketPath)
            return true
        }

        let expanded = (trimmed as NSString).expandingTildeInPath
        guard expanded.hasPrefix("/"), expanded.utf8.count < 104 else {
            socketPathError = "Enter an absolute Unix socket path shorter than 104 bytes, or leave it blank for the default."
            return false
        }
        socketPath = expanded
        defaults.set(expanded, forKey: Key.socketPath)
        return true
    }

    private enum Key {
        static let showInMenuBar = "showInMenuBar"
        static let showBatteryPercentage = "showBatteryPercentage"
        static let showPlaybackAnimation = "showPlaybackAnimation"
        static let socketPath = "socketPath"
    }
}
