import SwiftUI
import KCDKit

struct KCDSettingsView: View {
    @ObservedObject var model: KCDBarModel
    @ObservedObject var preferences: KCDBarPreferences

    @State private var socketPathDraft = ""

    var body: some View {
        Form {
            Section("General") {
                Toggle("Launch KCDBar at login", isOn: Binding(
                    get: { preferences.launchAtLoginEnabled },
                    set: { preferences.setLaunchAtLogin($0) }
                ))
                if preferences.launchAtLoginNeedsApproval {
                    Text("Allow KCDBar in System Settings → General → Login Items.")
                        .font(.caption).foregroundStyle(.secondary)
                }
                if let error = preferences.launchAtLoginError {
                    Text(error).font(.caption).foregroundStyle(.red)
                }
                Toggle("Show in menu bar", isOn: $preferences.showInMenuBar)
                Toggle("Show battery percentage", isOn: $preferences.showBatteryPercentage)
                Toggle("Show playback animation", isOn: $preferences.showPlaybackAnimation)
            }

            Section("Service") {
                Toggle("Run kcd in the background", isOn: Binding(
                    get: { model.daemonControl.isServiceLoaded ?? false },
                    set: { enabled in
                        Task {
                            if enabled { await model.daemonControl.start() }
                            else { await model.daemonControl.stop() }
                        }
                    }
                ))
                .disabled(model.daemonControl.isChangingService || model.daemonControl.isServiceLoaded == nil || !isServiceInstalled)
                if let error = model.daemonControl.startError {
                    Text(error).font(.caption).foregroundStyle(.red)
                }
            }

            Section("Connection") {
                TextField("Unix socket path", text: $socketPathDraft)
                    .textFieldStyle(.roundedBorder)
                HStack {
                    Button("Apply") {
                        guard preferences.setSocketPath(socketPathDraft) else { return }
                        model.applySocketPath()
                    }
                    Button("Use Default") {
                        socketPathDraft = ""
                        guard preferences.setSocketPath("") else { return }
                        model.applySocketPath()
                    }
                    .buttonStyle(.borderless)
                    Spacer()
                }
                if let error = preferences.socketPathError {
                    Text(error).font(.caption).foregroundStyle(.red)
                }
                Text("Default: \(IPCClient.defaultSocketPath())")
                    .font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
        }
        .formStyle(.grouped)
        .frame(width: 470, height: 410)
        .onAppear {
            preferences.refreshLaunchAtLoginStatus()
            Task { await model.daemonControl.refreshServiceStatus() }
            socketPathDraft = preferences.socketPath
        }
    }

    private var isServiceInstalled: Bool {
        if case .ready = model.daemonControl.installation { return true }
        return false
    }
}
