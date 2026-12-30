// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraLark",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraLark", targets: ["LuminyraLark"])],
    targets: [
        .target(name: "LuminyraLark", path: swift + "Sources/LuminyraLark"),
        .testTarget(name: "LuminyraLarkTests", dependencies: ["LuminyraLark"],
                    path: swift + "Tests/LuminyraLarkTests"),
    ],
    swiftLanguageModes: [.v6]
)
