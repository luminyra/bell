// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraBell",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraBell", targets: ["LuminyraBell"])],
    targets: [
        .target(name: "LuminyraBell", path: swift + "Sources/LuminyraBell"),
        .testTarget(name: "LuminyraBellTests", dependencies: ["LuminyraBell"],
                    path: swift + "Tests/LuminyraBellTests"),
    ],
    swiftLanguageModes: [.v6]
)
