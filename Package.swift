// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 clients/apple 引用同一份清单。
let apple = Context.packageDirectory.hasSuffix("/clients/apple") ? "" : "clients/apple/"

let package = Package(
    name: "LuminyraLark",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraLark", targets: ["LuminyraLark"])],
    targets: [
        .target(name: "LuminyraLark", path: apple + "Sources/LuminyraLark"),
        .testTarget(name: "LuminyraLarkTests", dependencies: ["LuminyraLark"],
                    path: apple + "Tests/LuminyraLarkTests"),
    ],
    swiftLanguageModes: [.v6]
)
