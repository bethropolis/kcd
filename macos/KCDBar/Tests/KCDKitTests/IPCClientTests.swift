import Foundation
import Testing
@testable import KCDKit

struct IPCClientTests {
    @Test func helloFailsPromptlyWhenSocketDoesNotExist() async throws {
        let path = "/tmp/kcdbar-missing-\(UUID().uuidString).sock"
        let client = IPCClient(socketPath: path)
        try await withThrowingTaskGroup(of: Bool.self) { group in
            group.addTask {
                do {
                    _ = try await client.hello()
                    return false
                } catch {
                    return true
                }
            }
            group.addTask {
                try await Task.sleep(for: .seconds(3))
                throw TimeoutError()
            }
            let first = try await group.next()!
            group.cancelAll()
            #expect(first)
        }
    }
}

private struct TimeoutError: Error {}
