// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "KCDBar",
    platforms: [.macOS(.v14)],
    products: [
        .library(name: "KCDKit", targets: ["KCDKit"]),
        .executable(name: "KCDBar", targets: ["KCDBar"]),
    ],
    targets: [
        .target(name: "KCDKit"),
        .executableTarget(name: "KCDBar", dependencies: ["KCDKit"]),
        .testTarget(
            name: "KCDKitTests",
            dependencies: ["KCDKit"],
            resources: [.copy("Fixtures")]
        ),
    ]
)
