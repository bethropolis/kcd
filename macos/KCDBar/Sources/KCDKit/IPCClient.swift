import Foundation
import Network

public actor IPCClient {
    public static let apiVersion = 2

    private var socketPath: String
    private let queue = DispatchQueue(label: "io.github.bethropolis.kcd.ipc")
    private var commandConnection: NWConnection?
    private var commandSetup: Task<KCDHelloResponse, Error>?
    private var commandReader: Task<Void, Never>?
    private var helloResponse: KCDHelloResponse?
    private var nextRequestID: UInt64 = 1
    private var pending: [String: CheckedContinuation<IPCResponse, Error>] = [:]

    public init(socketPath: String = IPCClient.defaultSocketPath()) {
        self.socketPath = socketPath
    }

    public func updateSocketPath(_ path: String) {
        guard socketPath != path else { return }
        socketPath = path
        commandSetup?.cancel()
        commandSetup = nil
        commandReader?.cancel()
        commandReader = nil
        helloResponse = nil
        let oldConnection = commandConnection
        commandConnection = nil
        for continuation in pending.values {
            continuation.resume(throwing: IPCClientError.disconnected)
        }
        pending.removeAll()
        oldConnection?.cancel()
    }

    public static func defaultSocketPath(environment: [String: String] = ProcessInfo.processInfo.environment,
                                         homeDirectory: String = NSHomeDirectory()) -> String {
        let configuredRuntime = environment["XDG_RUNTIME_DIR"].flatMap { $0.isEmpty ? nil : $0 }
        let runtimeBase = configuredRuntime ?? "\(homeDirectory)/Library/Caches/kcd-run"
        var runtimeDirectory = "\(runtimeBase)/kcd"
        if let instance = environment["KCD_INSTANCE"], !instance.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            let sanitized = String(instance.trimmingCharacters(in: .whitespacesAndNewlines).map { character in
                character.isASCII && (character.isLetter || character.isNumber || character == "-" || character == "_")
                    ? character
                    : "-"
            })
            runtimeDirectory += "-\(sanitized)"
        }
        return "\(runtimeDirectory)/kcd.sock"
    }

    public func hello() async throws -> KCDHelloResponse {
        if let helloResponse { return helloResponse }
        if let commandSetup { return try await commandSetup.value }

        let setup = Task { try await self.establishCommandSession() }
        commandSetup = setup
        do {
            let hello = try await setup.value
            helloResponse = hello
            commandSetup = nil
            return hello
        } catch {
            commandSetup = nil
            throw error
        }
    }

    public func call(_ command: String, payload: JSONValue? = nil,
                     timeout: TimeInterval = 30) async throws -> IPCResponse {
        _ = try await hello()
        return try await sendCommand(command, payload: payload, timeout: timeout)
    }

    public func pair(deviceID: String, reject: Bool = false) async throws -> String? {
        var payload: [String: JSONValue] = ["deviceId": .string(deviceID)]
        if reject { payload["reject"] = .boolean(true) }
        let response = try await call("pair", payload: .object(payload))
        guard response.ok else {
            throw IPCClientError.daemon(response.error ?? "pairing request failed", code: response.code)
        }
        guard case .object(let data)? = response.data,
              case .string(let verificationKey)? = data["verificationKey"] else {
            return nil
        }
        return verificationKey
    }

    public func deviceAction(_ command: String, deviceID: String,
                             timeout: TimeInterval = 30) async throws {
        let response = try await call(command, payload: .object(["deviceId": .string(deviceID)]),
                                      timeout: timeout)
        guard response.ok else {
            throw IPCClientError.daemon(response.error ?? "\(command) failed", code: response.code)
        }
    }

    public func shareFile(deviceID: String, fileURL: URL) async throws {
        let response = try await call("share", payload: .object([
            "deviceId": .string(deviceID),
            "filePath": .string(fileURL.path),
        ]))
        guard response.ok else {
            throw IPCClientError.daemon(response.error ?? "file share failed", code: response.code)
        }
    }

    public func mountSFTP(deviceID: String) async throws -> String {
		let response = try await call("sftp_mount_local",
		                              payload: .object(["deviceId": .string(deviceID)]),
		                              timeout: 60)
		guard response.ok else {
			throw IPCClientError.daemon(response.error ?? "SFTP mount failed", code: response.code)
		}
		guard case .object(let data)? = response.data,
			  case .string(let path)? = data["path"] else {
			throw IPCClientError.daemon("SFTP mount succeeded without returning a mount path", code: nil)
		}
		return path
    }

    public func unmountSFTP(deviceID: String) async throws {
        // The daemon bounds the release at 15s; leave headroom for the reply
        // so one wedged NetFS unmount cannot leave every action disabled.
        try await deviceAction("sftp_unmount", deviceID: deviceID, timeout: 20)
    }

    public func mprisAction(deviceID: String, player: String, action: String? = nil,
                            setPosition: Int64? = nil, volume: Int? = nil) async throws {
        var payload: [String: JSONValue] = [
            "deviceId": .string(deviceID),
            "player": .string(player),
        ]
        if let action { payload["action"] = .string(action) }
        if let setPosition { payload["setPosition"] = .integer(setPosition) }
        if let volume { payload["volume"] = .integer(Int64(volume)) }
        let response = try await call("mpris_action", payload: .object(payload))
        guard response.ok else {
            throw IPCClientError.daemon(response.error ?? "media action failed", code: response.code)
        }
    }

    public func notificationReply(deviceID: String, replyID: String, message: String) async throws {
        try await notificationCommand("notify_reply", payload: [
            "deviceId": .string(deviceID), "replyId": .string(replyID), "message": .string(message),
        ])
    }

    public func notificationDismiss(deviceID: String, notificationID: String) async throws {
        try await notificationCommand("notify_dismiss", payload: [
            "deviceId": .string(deviceID), "notificationId": .string(notificationID),
        ])
    }

    public func notificationAction(deviceID: String, notificationID: String, action: String) async throws {
        try await notificationCommand("notify_action", payload: [
            "deviceId": .string(deviceID), "notificationId": .string(notificationID), "action": .string(action),
        ])
    }

    private func notificationCommand(_ command: String, payload: [String: JSONValue]) async throws {
        let response = try await call(command, payload: .object(payload))
        guard response.ok else {
            throw IPCClientError.daemon(response.error ?? "\(command) failed", code: response.code)
        }
    }

    public func watch(
        events: [String] = KCDIPCEventType.menuBarEvents,
        handles: [String] = ["notifications"]
    ) -> AsyncStream<KCDWatchItem> {
        AsyncStream(bufferingPolicy: .bufferingNewest(512)) { continuation in
            let task = Task { await self.runWatch(events: events, handles: handles, continuation: continuation) }
            continuation.onTermination = { @Sendable _ in task.cancel() }
        }
    }

    private func establishCommandSession() async throws -> KCDHelloResponse {
        let connection = try await openConnection()
        commandConnection = connection
        let reader = NWLineReader(connection: connection)
        commandReader = Task { await self.readCommandResponses(reader, connection: connection) }
        do {
            let payload: JSONValue = .object([
                "client": .string("KCDBar"),
                "clientVersion": .string("0.1.0"),
                "apiVersions": .array([.integer(Int64(Self.apiVersion))]),
                "keepAlive": .boolean(true),
            ])
            let response = try await sendCommand("hello", payload: payload, timeout: 30)
            guard response.ok, let data = response.data else {
                throw IPCClientError.daemon(response.error ?? "daemon returned an empty hello response", code: response.code)
            }
            do {
                return try JSONDecoder.kcd.decode(KCDHelloResponse.self, from: JSONEncoder().encode(data))
            } catch {
                throw IPCClientError.invalidResponse("could not decode hello response: \(error.localizedDescription)")
            }
        } catch {
            commandReader?.cancel()
            commandReader = nil
            if commandConnection === connection { commandConnection = nil }
            connection.cancel()
            throw error
        }
    }

    private func sendCommand(_ command: String, payload: JSONValue?,
                             timeout: TimeInterval) async throws -> IPCResponse {
        guard let connection = commandConnection else {
            throw IPCClientError.disconnected
        }
        let id = nextRequestID
        nextRequestID &+= 1
        let request = IPCRequest(cmd: command, id: id, payload: payload)
        var frame = try JSONEncoder().encode(request)
        frame.append(0x0A)

        // A daemon handler stuck on a wedged filesystem must not leave the
        // caller suspended forever. The pending entry is removed so a late
        // reply is ignored instead of resuming a freed continuation.
        let watchdog = Task { [weak self] in
            try? await Task.sleep(for: .seconds(timeout))
            guard !Task.isCancelled else { return }
            await self?.failRequest(String(id), error: IPCClientError.timeout)
        }
        defer { watchdog.cancel() }

        return try await withCheckedThrowingContinuation { continuation in
            pending[String(id)] = continuation
            Task {
                do {
                    try await NWConnectionIO.send(frame, over: connection)
                } catch {
                    await self.failRequest(String(id), error: error)
                }
            }
        }
    }

    private func readCommandResponses(_ reader: NWLineReader, connection: NWConnection) async {
        do {
            while !Task.isCancelled {
                guard let line = try await reader.nextLine() else { throw IPCClientError.disconnected }
                guard let response = try? JSONDecoder.kcd.decode(IPCResponse.self, from: line),
                      let id = response.id else { continue }
                pending.removeValue(forKey: id)?.resume(returning: response)
            }
        } catch {
            commandConnectionEnded(connection, error: error)
        }
    }

    private func commandConnectionEnded(_ connection: NWConnection, error: Error) {
        guard commandConnection === connection else { return }
        commandConnection = nil
        helloResponse = nil
        commandReader = nil
        for continuation in pending.values {
            continuation.resume(throwing: error)
        }
        pending.removeAll()
    }

    private func failRequest(_ id: String, error: Error) {
        pending.removeValue(forKey: id)?.resume(throwing: error)
    }

    private func runWatch(events: [String], handles: [String], continuation: AsyncStream<KCDWatchItem>.Continuation) async {
        let delays: [UInt64] = [1, 2, 5, 10]
        var delayIndex = 0
        var since: UInt64 = 0
        var connectedAt: Date?
        continuation.yield(.connection(.reconnecting))

        while !Task.isCancelled {
            var connection: NWConnection?
            do {
                let capabilities = try await hello()
                continuation.yield(.capabilities(capabilities))
                let opened = try await openConnection()
                connection = opened
                let reader = NWLineReader(connection: opened)
                let negotiatedHandles = capabilities.features.contains("watchHandles") ? handles : []
                let payload: JSONValue = .object([
                    "events": .array(events.map(JSONValue.string)),
                    "handles": .array(negotiatedHandles.map(JSONValue.string)),
                    "since": .integer(Int64(clamping: since)),
                ])
                var request = try JSONEncoder().encode(IPCRequest(cmd: "watch", payload: payload))
                request.append(0x0A)
                try await NWConnectionIO.send(request, over: opened)

                guard let ackLine = try await reader.nextLine() else { throw IPCClientError.disconnected }
                let ack = try JSONDecoder.kcd.decode(IPCResponse.self, from: ackLine)
                guard ack.ok else {
                    throw IPCClientError.daemon(ack.error ?? "watch request rejected", code: ack.code)
                }

                connectedAt = Date()
                continuation.yield(.connection(.connected))
                var decoder = NDJSONEventDecoder()
                while !Task.isCancelled {
                    guard let chunk = try await NWConnectionIO.receive(over: opened) else {
                        throw IPCClientError.disconnected
                    }
                    for event in decoder.append(chunk) {
                        if event.knownType == .streamGap {
                            since = 0
                            throw IPCClientError.resyncRequired
                        }
                        if let sequence = event.seq { since = max(since, sequence) }
                        continuation.yield(.event(event))
                    }
                }
            } catch {
                connection?.cancel()
                if Task.isCancelled { break }
                if let connectedAt, Date().timeIntervalSince(connectedAt) >= 30 {
                    delayIndex = 0
                }
                connectedAt = nil
                continuation.yield(.connection(.reconnecting))
                let delay = delays[min(delayIndex, delays.count - 1)]
                delayIndex = min(delayIndex + 1, delays.count - 1)
                do {
                    try await Task.sleep(for: .seconds(delay))
                } catch {
                    break
                }
            }
        }
        continuation.finish()
    }

    private func openConnection() async throws -> NWConnection {
        let connection = NWConnection(to: .unix(path: socketPath), using: .tcp)
        try await NWConnectionIO.start(connection, on: queue)
        return connection
    }
}

public enum IPCClientError: LocalizedError {
    case disconnected
    case resyncRequired
    case timeout
    case daemon(String, code: String?)
    case invalidResponse(String)

    public var errorDescription: String? {
        switch self {
        case .disconnected:
            return "kcd daemon connection closed"
        case .resyncRequired:
            return "kcd event history expired; requesting a fresh snapshot"
        case .timeout:
            return "kcd daemon did not respond in time"
        case .daemon(let message, let code):
            if let code { return "\(message) (\(code))" }
            return message
        case .invalidResponse(let message):
            return message
        }
    }
}

private final class NWLineReader: @unchecked Sendable {
    private let connection: NWConnection
    private var decoder = NDJSONLineDecoder()
    private var queued: [Data] = []

    init(connection: NWConnection) {
        self.connection = connection
    }

    func nextLine() async throws -> Data? {
        while queued.isEmpty {
            guard let data = try await NWConnectionIO.receive(over: connection) else { return nil }
            queued.append(contentsOf: decoder.append(data))
        }
        return queued.removeFirst()
    }
}

private enum NWConnectionIO {
    static func start(_ connection: NWConnection, on queue: DispatchQueue) async throws {
        try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
            connection.stateUpdateHandler = { state in
                switch state {
                case .ready:
                    connection.stateUpdateHandler = nil
                    continuation.resume()
                case .failed(let error):
                    connection.stateUpdateHandler = nil
                    continuation.resume(throwing: error)
                case .waiting(let error):
                    connection.stateUpdateHandler = nil
                    connection.cancel()
                    continuation.resume(throwing: error)
                case .cancelled:
                    connection.stateUpdateHandler = nil
                    continuation.resume(throwing: IPCClientError.disconnected)
                default:
                    break
                }
            }
            connection.start(queue: queue)
        }
    }

    static func send(_ data: Data, over connection: NWConnection) async throws {
        try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Void, Error>) in
            connection.send(content: data, completion: .contentProcessed { error in
                if let error {
                    continuation.resume(throwing: error)
                } else {
                    continuation.resume()
                }
            })
        }
    }

    static func receive(over connection: NWConnection) async throws -> Data? {
        try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Data?, Error>) in
                connection.receive(minimumIncompleteLength: 1, maximumLength: 64 * 1024) { data, _, complete, error in
                    if let error {
                        continuation.resume(throwing: error)
                    } else if let data, !data.isEmpty {
                        continuation.resume(returning: data)
                    } else if complete {
                        continuation.resume(returning: nil)
                    } else {
                        continuation.resume(returning: Data())
                    }
                }
            }
        } onCancel: {
            connection.cancel()
        }
    }
}

extension KCDIPCEventType {
    public static let menuBarEvents: [String] = [
        "device.added", "device.removed", "device.connected", "device.disconnected",
        "pair.requested", "pair.accepted", "pair.rejected", "battery.update",
        "connectivity.update", "notification", "notification.canceled", "share.progress",
        "share.complete", "share.text", "share.url", "ping.received", "telephony.ringing",
        "telephony.missed", "telephony.talking", "telephony.canceled", "sftp.mounted",
        "sftp.unmounted", "ring.received",
    ]

    public static let menuBarEventsWithMedia = menuBarEvents + [mprisUpdate.rawValue]
}
