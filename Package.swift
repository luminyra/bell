// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 clients/apple 引用同一份清单。
let apple = Context.packageDirectory.hasSuffix("/clients/apple") ? "" : "clients/apple/"

let package = Package(
    name: "LuminyraBell",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraBell", targets: ["LuminyraBell"])],
    targets: [
        .target(name: "LuminyraBell", path: apple + "Sources/LuminyraBell"),
        .testTarget(name: "LuminyraBellTests", dependencies: ["LuminyraBell"],
                    path: apple + "Tests/LuminyraBellTests"),
    ],
    swiftLanguageModes: [.v6]
)
