import Foundation

public enum JSONValue: Codable, Sendable, Equatable {
    case string(String)
    case integer(Int64)
    case number(Double)
    case boolean(Bool)
    case object([String: JSONValue])
    case array([JSONValue])
    case null

    public init(from decoder: Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let value = try? container.decode(Bool.self) {
            self = .boolean(value)
        } else if let value = try? container.decode(Int64.self) {
            self = .integer(value)
        } else if let value = try? container.decode(Double.self) {
            self = .number(value)
        } else if let value = try? container.decode(String.self) {
            self = .string(value)
        } else if let value = try? container.decode([String: JSONValue].self) {
            self = .object(value)
        } else if let value = try? container.decode([JSONValue].self) {
            self = .array(value)
        } else {
            throw DecodingError.dataCorruptedError(in: container, debugDescription: "Unsupported JSON value")
        }
    }

    public func encode(to encoder: Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .string(let value): try container.encode(value)
        case .integer(let value): try container.encode(value)
        case .number(let value): try container.encode(value)
        case .boolean(let value): try container.encode(value)
        case .object(let value): try container.encode(value)
        case .array(let value): try container.encode(value)
        case .null: try container.encodeNil()
        }
    }
}

public enum KCDIPCEventType: String, Codable, Sendable, CaseIterable {
    case deviceAdded = "device.added"
    case deviceRemoved = "device.removed"
    case deviceConnected = "device.connected"
    case deviceDisconnected = "device.disconnected"
    case pairRequested = "pair.requested"
    case pairAccepted = "pair.accepted"
    case pairRejected = "pair.rejected"
    case batteryUpdate = "battery.update"
    case batteryThreshold = "battery.threshold"
    case notification
    case notificationCanceled = "notification.canceled"
    case shareProgress = "share.progress"
    case shareComplete = "share.complete"
    case shareText = "share.text"
    case shareURL = "share.url"
    case pingReceived = "ping.received"
    case connectivityUpdate = "connectivity.update"
    case telephonyRinging = "telephony.ringing"
    case telephonyMissed = "telephony.missed"
    case telephonyTalking = "telephony.talking"
    case telephonyCanceled = "telephony.canceled"
    case sftpMount = "sftp.mount"
    case sftpMounted = "sftp.mounted"
    case sftpUnmounted = "sftp.unmounted"
    case runCommandOutput = "runcommand.output"
    case volumeUpdate = "volume.update"
    case lockState = "lock.state"
    case smsIncoming = "sms.incoming"
    case smsAttachment = "sms.attachment"
    case ringReceived = "ring.received"
    case contactsUpdated = "contacts.updated"
    case mprisUpdate = "mpris.update"
    case stateSnapshot = "state.snapshot"
    case streamGap = "stream.gap"
    case prompt
    case digitizerSession = "digitizer.session"
}

public struct KCDIPCEvent: Decodable, Sendable, Equatable {
    public let seq: UInt64?
    public let type: String
    public let timestamp: String?
    public let deviceId: String?
    public let payload: JSONValue?

    public var knownType: KCDIPCEventType? { KCDIPCEventType(rawValue: type) }

    public func decodePayload<T: Decodable>(_ type: T.Type) throws -> T? {
        guard let payload else { return nil }
        return try JSONDecoder.kcd.decode(T.self, from: JSONEncoder().encode(payload))
    }
}

public enum KCDEventTimestamp {
    /// Parses the daemon's RFC3339 event timestamp, falling back to local
    /// receive time when it is absent or malformed.
    public static func date(from value: String?, now: Date = Date()) -> Date {
        guard let value, !value.isEmpty else { return now }
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let date = fractional.date(from: value) { return date }
        let plain = ISO8601DateFormatter()
        plain.formatOptions = [.withInternetDateTime]
        return plain.date(from: value) ?? now
    }
}

public struct KCDSnapshot: Decodable, Sendable, Equatable {
    public let devices: [KCDDeviceSummary]
}

public struct KCDNotificationMessage: Decodable, Sendable, Equatable {
    public let sender: String
    public let content: String
}

public struct KCDNotificationPayload: Decodable, Sendable, Equatable {
    public let id: String
    public let appName: String
    public let title: String
    public let text: String
    public let ticker: String?
    public let groupName: String?
    public let actions: [String]
    public let conversation: [KCDNotificationMessage]
    public let silent: Bool
    public let requestReplyId: String?
    public let payloadHash: String?
    public let iconPath: String?
    public let iconUpdate: Bool

    public init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        id = try values.decodeIfPresent(String.self, forKey: .id) ?? ""
        appName = try values.decodeIfPresent(String.self, forKey: .appName) ?? ""
        title = try values.decodeIfPresent(String.self, forKey: .title) ?? ""
        text = try values.decodeIfPresent(String.self, forKey: .text) ?? ""
        ticker = try values.decodeIfPresent(String.self, forKey: .ticker)
        groupName = try values.decodeIfPresent(String.self, forKey: .groupName)
        actions = try values.decodeIfPresent([String].self, forKey: .actions) ?? []
        conversation = try values.decodeIfPresent([KCDNotificationMessage].self, forKey: .conversation) ?? []
        silent = try values.decodeIfPresent(Bool.self, forKey: .silent) ?? false
        requestReplyId = try values.decodeIfPresent(String.self, forKey: .requestReplyId)
        payloadHash = try values.decodeIfPresent(String.self, forKey: .payloadHash)
        iconPath = try values.decodeIfPresent(String.self, forKey: .iconPath)
        iconUpdate = try values.decodeIfPresent(Bool.self, forKey: .iconUpdate) ?? false
    }

    private enum CodingKeys: String, CodingKey {
        case id, appName, title, text, ticker, groupName, actions, conversation, silent, requestReplyId
        case payloadHash, iconPath, iconUpdate
    }
}

public struct KCDRemoteNotification: Sendable, Equatable, Identifiable {
    public let deviceID: String
    public let notificationID: String
    public let appName: String
    public let title: String
    public let text: String
    public let ticker: String?
    public let groupName: String?
    public let actions: [String]
    public let conversation: [KCDNotificationMessage]
    public let silent: Bool
    public let requestReplyId: String?
    public let receivedAt: Date
    public let payloadHash: String?
    public let appIconPath: String?

    public var id: String { "\(deviceID)|\(notificationID)" }

    public init(deviceID: String, notificationID: String, appName: String, title: String, text: String,
                ticker: String? = nil, groupName: String? = nil, actions: [String] = [],
                conversation: [KCDNotificationMessage] = [], silent: Bool = false,
                requestReplyId: String? = nil, receivedAt: Date = Date(),
                payloadHash: String? = nil, appIconPath: String? = nil) {
        self.deviceID = deviceID
        self.notificationID = notificationID
        self.appName = appName
        self.title = title
        self.text = text
        self.ticker = ticker
        self.groupName = groupName
        self.actions = actions
        self.conversation = conversation
        self.silent = silent
        self.requestReplyId = requestReplyId
        self.receivedAt = receivedAt
        self.payloadHash = payloadHash
        self.appIconPath = appIconPath
    }

}

public struct KCDDeviceSummary: Decodable, Sendable, Equatable, Identifiable {
    public var id: String
    public var name: String
    public var type: String
    public var state: String
    public var connected: Bool
    public var connectedSince: Int64?
    public var lastSeen: String?
    public var battery: KCDBatteryStatus?
    public var media: KCDMediaState?
    public var signal: KCDSignalState?
    public var sftp: KCDSftpMountState?
    public var verificationKey: String?

    public init(id: String, name: String, type: String, state: String, connected: Bool,
                lastSeen: String? = nil, connectedSince: Int64? = nil,
                battery: KCDBatteryStatus? = nil, media: KCDMediaState? = nil,
                signal: KCDSignalState? = nil, sftp: KCDSftpMountState? = nil,
                verificationKey: String? = nil) {
        self.id = id
        self.name = name
        self.type = type
        self.state = state
        self.connected = connected
        self.connectedSince = connectedSince
        self.lastSeen = lastSeen
        self.battery = battery
        self.media = media
        self.signal = signal
        self.sftp = sftp
        self.verificationKey = verificationKey
    }
}

public struct KCDSignalState: Decodable, Sendable, Equatable {
    public let signalStrengths: [String: KCDSignalStrength]

    public init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        signalStrengths = try values.decodeIfPresent([String: KCDSignalStrength].self, forKey: .signalStrengths) ?? [:]
    }

    private enum CodingKeys: String, CodingKey { case signalStrengths }
}

public struct KCDSignalStrength: Decodable, Sendable, Equatable {
    public let networkType: String
    public let networkDetailedType: String?
    public let signalStrength: Int
}

public struct KCDSftpMountState: Decodable, Sendable, Equatable {
    public let mounted: Bool
    public let mountPoint: String?

    public init(mounted: Bool, mountPoint: String? = nil) {
        self.mounted = mounted
        self.mountPoint = mountPoint
    }
}

public struct KCDBatteryStatus: Decodable, Sendable, Equatable {
    public var charge: Int
    public var charging: Bool
    public var batteryAgeMs: Int64

    public init(charge: Int, charging: Bool, batteryAgeMs: Int64) {
        self.charge = charge
        self.charging = charging
        self.batteryAgeMs = batteryAgeMs
    }
}

public struct KCDMediaState: Decodable, Sendable, Equatable {
    public let player: String
    public let title: String
    public let artist: String
    public let album: String
    public let albumArtUrl: String
    public let artPending: Bool
    public let url: String?
    public let length: Int64
    public let pos: Int64
    public let posAnchorMs: Int64
    public let isPlaying: Bool
    public let volume: Int
    public let canControl: Bool
    public let canGoNext: Bool
    public let canGoPrevious: Bool
    public let canPause: Bool
    public let canPlay: Bool
    public let canSeek: Bool
    public let playbackStatus: String
    public let shuffle: Bool?
    public let loopStatus: String?
    public let mediaAgeMs: Int64?

    public init(from decoder: Decoder) throws {
        let values = try decoder.container(keyedBy: CodingKeys.self)
        player = try values.decodeIfPresent(String.self, forKey: .player) ?? ""
        title = try values.decodeIfPresent(String.self, forKey: .title) ?? ""
        artist = try values.decodeIfPresent(String.self, forKey: .artist) ?? ""
        album = try values.decodeIfPresent(String.self, forKey: .album) ?? ""
        albumArtUrl = try values.decodeIfPresent(String.self, forKey: .albumArtUrl) ?? ""
        artPending = try values.decodeIfPresent(Bool.self, forKey: .artPending) ?? false
        url = try values.decodeIfPresent(String.self, forKey: .url)
        length = try values.decodeIfPresent(Int64.self, forKey: .length) ?? 0
        pos = try values.decodeIfPresent(Int64.self, forKey: .pos) ?? 0
        posAnchorMs = try values.decodeIfPresent(Int64.self, forKey: .posAnchorMs) ?? 0
        isPlaying = try values.decodeIfPresent(Bool.self, forKey: .isPlaying) ?? false
        volume = try values.decodeIfPresent(Int.self, forKey: .volume) ?? -1
        canControl = try values.decodeIfPresent(Bool.self, forKey: .canControl) ?? false
        canGoNext = try values.decodeIfPresent(Bool.self, forKey: .canGoNext) ?? false
        canGoPrevious = try values.decodeIfPresent(Bool.self, forKey: .canGoPrevious) ?? false
        canPause = try values.decodeIfPresent(Bool.self, forKey: .canPause) ?? false
        canPlay = try values.decodeIfPresent(Bool.self, forKey: .canPlay) ?? false
        canSeek = try values.decodeIfPresent(Bool.self, forKey: .canSeek) ?? false
        playbackStatus = try values.decodeIfPresent(String.self, forKey: .playbackStatus) ?? ""
        shuffle = try values.decodeIfPresent(Bool.self, forKey: .shuffle)
        loopStatus = try values.decodeIfPresent(String.self, forKey: .loopStatus)
        mediaAgeMs = try values.decodeIfPresent(Int64.self, forKey: .mediaAgeMs)
    }

    public func livePosition(atUnixMillis nowMs: Int64) -> Int64 {
        let sampledPosition = max(0, pos)
        guard isPlaying, posAnchorMs > 0 else { return sampledPosition }
        let extrapolated = sampledPosition + max(0, nowMs - posAnchorMs)
        return length > 0 ? min(length, extrapolated) : extrapolated
    }

    private enum CodingKeys: String, CodingKey {
        case player, title, artist, album, albumArtUrl, artPending, url, length, pos, posAnchorMs
        case isPlaying, volume, canControl, canGoNext, canGoPrevious, canPause, canPlay, canSeek
        case playbackStatus, shuffle, loopStatus, mediaAgeMs
    }
}

public enum KCDTransferDirection: Sendable, Equatable {
    case sent
    case received
}

public struct KCDFileTransfer: Sendable, Equatable, Identifiable {
    public let id: String
    public let deviceID: String
    public let file: String
    public let direction: KCDTransferDirection
    public var current: Int64
    public var total: Int64
    public var success: Bool?
    public var error: String?

    public var fractionCompleted: Double? {
        guard total > 0 else { return nil }
        return min(1, max(0, Double(current) / Double(total)))
    }

    public init(deviceID: String, file: String, current: Int64 = 0, total: Int64 = 0,
                success: Bool? = nil, error: String? = nil, direction: KCDTransferDirection = .received) {
        self.id = "\(deviceID):\(file)"
        self.deviceID = deviceID
        self.file = file
        self.direction = direction
        self.current = current
        self.total = total
        self.success = success
        self.error = error
    }
}

public struct KCDHelloResponse: Decodable, Sendable, Equatable {
    public let apiVersion: Int
    public let daemonVersion: String
    public let commands: [String]
    public let events: [String]
    public let optInEvents: [String]
    public let plugins: [String: Bool]
    public let features: [String]

    public init(apiVersion: Int, daemonVersion: String, commands: [String], events: [String],
                optInEvents: [String], plugins: [String: Bool], features: [String]) {
        self.apiVersion = apiVersion
        self.daemonVersion = daemonVersion
        self.commands = commands
        self.events = events
        self.optInEvents = optInEvents
        self.plugins = plugins
        self.features = features
    }
}

public struct IPCResponse: Decodable, Sendable, Equatable {
    public let id: String?
    public let ok: Bool
    public let error: String?
    public let code: String?
    public let data: JSONValue?

    enum CodingKeys: String, CodingKey { case id, ok, error, code, data }

    public init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        if let stringID = try? container.decode(String.self, forKey: .id) {
            id = stringID
        } else if let numberID = try? container.decode(UInt64.self, forKey: .id) {
            id = String(numberID)
        } else {
            id = nil
        }
        ok = try container.decode(Bool.self, forKey: .ok)
        error = try container.decodeIfPresent(String.self, forKey: .error)
        code = try container.decodeIfPresent(String.self, forKey: .code)
        data = try container.decodeIfPresent(JSONValue.self, forKey: .data)
    }
}

public enum KCDConnectionState: Sendable, Equatable {
    case connected
    case reconnecting
}

public enum KCDWatchItem: Sendable, Equatable {
    case event(KCDIPCEvent)
    case connection(KCDConnectionState)
    case capabilities(KCDHelloResponse)
}

public struct IPCRequest: Encodable, Sendable {
    public let cmd: String
    public let id: UInt64?
    public let payload: JSONValue?

    public init(cmd: String, id: UInt64? = nil, payload: JSONValue? = nil) {
        self.cmd = cmd
        self.id = id
        self.payload = payload
    }
}

extension JSONDecoder {
    static var kcd: JSONDecoder {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        return decoder
    }
}
