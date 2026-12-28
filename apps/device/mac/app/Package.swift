// swift-tools-version: 6.0
import PackageDescription

// What a person sees of Openarity on a Mac. It draws what the program beneath it tells
// (internal/shell), and decides nothing.
let package = Package(
	name: "Openarity",
	platforms: [.macOS(.v14)],
	targets: [
		.target(name: "Window"),
		.executableTarget(name: "Openarity", dependencies: ["Window"]),
		.executableTarget(name: "Drawn", dependencies: ["Window"]), // each screen as a picture, for a look at it
		.testTarget(name: "WindowTests", dependencies: ["Window"]),
	]
)
