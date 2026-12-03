import Foundation

public struct NDJSONLineDecoder: Sendable {
    private var buffer = Data()

    public init() {}

    public mutating func append(_ data: Data) -> [Data] {
        buffer.append(data)
        var lines: [Data] = []
        while let newline = buffer.firstIndex(of: 0x0A) {
            var line = Data(buffer[..<newline])
            buffer.removeSubrange(...newline)
            if line.last == 0x0D {
                line.removeLast()
            }
            if !line.isEmpty {
                lines.append(line)
            }
        }
        return lines
    }
}

public struct NDJSONEventDecoder: Sendable {
    private var lines = NDJSONLineDecoder()

    public init() {}

    public mutating func append(_ data: Data) -> [KCDIPCEvent] {
        lines.append(data).compactMap { line in
            guard let event = try? JSONDecoder.kcd.decode(KCDIPCEvent.self, from: line),
                  event.knownType != nil else {
                return nil
            }
            return event
        }
    }
}
