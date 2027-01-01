import Foundation
import Observation

/// Core is the program beneath the window: the agents' hands, the chat, and all that is
/// decided. It begins and ends with the app, and is started again where it ends by itself.
/// Nothing is done twice by that: a new one hears what comes from then on.
@MainActor @Observable
public final class Core {
	public private(set) var shows = Shows()
	/// Whether it told anything yet, and whether it keeps ending, so that nobody starts it any more.
	public private(set) var begun = false
	public private(set) var broken = false
	/// How often it was told to have gone quiet, also where the next was told before that was seen.
	@ObservationIgnored public private(set) var quiets = 0

	@ObservationIgnored private let program: URL
	@ObservationIgnored private let arguments: [String]
	@ObservationIgnored private var running: Process?
	@ObservationIgnored private var input: FileHandle?
	@ObservationIgnored private var starts: [Date] = []
	@ObservationIgnored private var over = false
	@ObservationIgnored private var allows: Task<Void, Never>?

	public init(program: URL, arguments: [String] = ["run"]) {
		self.program = program
		self.arguments = arguments
	}

	/// For a window with nothing beneath it, as in a picture of it.
	public init(shows: Shows) {
		program = URL(filePath: "/usr/bin/false")
		arguments = []
		self.shows = shows
		begun = true
	}

	/// It is started so often in a minute, and then only by a person.
	static let startsMost = 5

	public func start() {
		broken = false
		starts = starts.filter { $0.timeIntervalSinceNow > -60 } + [.now]
		if starts.count > Self.startsMost {
			starts = []
			broken = true
			return
		}
		let p = Process(), stdin = Pipe(), stdout = Pipe()
		p.executableURL = program
		p.arguments = arguments + (shows.left == .quiet ? ["quiet"] : []) // it goes on as the last one did
		p.standardInput = stdin
		p.standardOutput = stdout
		p.standardError = Self.log()
		do { try p.run() } catch {
			broken = true
			return
		}
		running = p
		input = stdin.fileHandleForWriting
		Task {
			for await line in Self.lines(of: stdout.fileHandleForReading) {
				do {
					shows = try JSONDecoder().decode(Shows.self, from: line)
					if shows.left == .quiet { quiets += 1 }
					begun = true
				} catch { // what it holds is theirs, and is written nowhere
					try? Self.log().write(contentsOf: Data("the window does not understand what it is told: \(type(of: error))\n".utf8))
				}
			}
			await ended()
		}
	}

	private func ended() async {
		input = nil
		running = nil
		guard !over else { return }
		// What it showed is over with it: a question that nobody waits for any more.
		shows.ask = nil
		shows.busy = false
		begun = false
		try? await Task.sleep(for: .seconds(1))
		if !over { start() }
	}

	/// The program ends as its input does.
	public func stop() {
		over = true
		try? input?.close()
	}

	/// Whether somebody was there to hear it.
	@discardableResult public func does(_ d: Does) -> Bool {
		if d.do == .pictures { awaits() }
		guard let input, let line = try? JSONEncoder().encode(d) else { return false }
		return (try? input.write(contentsOf: line + [10])) != nil
	}

	/// macOS lets a program take pictures from its next start on. So once they allowed it, it is
	/// started again, as soon as nobody is at work or talks, and nothing they said is kept there.
	private func awaits() {
		allows?.cancel()
		allows = Task { [program] in
			for _ in 0 ..< Self.asksMost {
				try? await Task.sleep(for: Self.asksEach)
				guard !Task.isCancelled, !over else { return }
				guard await Self.says(yes: program, to: "sees") else { continue }
				while shows.busy || shows.ask != nil || !shows.kept.isEmpty || shows.voice?.talks == true {
					try? await Task.sleep(for: Self.asksEach)
					if Task.isCancelled || over { return }
				}
				try? input?.close()
				return
			}
		}
	}

	static var asksEach = Duration.seconds(2)
	private static let asksMost = 150

	/// Whether a program says yes to a question, by how it ends.
	private static func says(yes program: URL, to question: String) async -> Bool {
		await withCheckedContinuation { over in
			let p = Process()
			p.executableURL = program
			p.arguments = [question]
			p.standardInput = FileHandle.nullDevice
			p.standardOutput = FileHandle.nullDevice
			p.standardError = FileHandle.nullDevice
			p.terminationHandler = { over.resume(returning: $0.terminationStatus == 0) }
			do { try p.run() } catch { over.resume(returning: false) }
		}
	}

	/// What a program writes, a line at a time, until it ends.
	private static func lines(of handle: FileHandle) -> AsyncStream<Data> {
		AsyncStream { more in
			Thread.detachNewThread {
				var rest = Data()
				while case let piece = handle.availableData, !piece.isEmpty {
					rest.append(piece)
					while let end = rest.firstIndex(of: 10) {
						more.yield(Data(rest[rest.startIndex ..< end]))
						rest = Data(rest[(end + 1)...])
					}
				}
				more.finish()
			}
		}
	}

	/// Where it says what went wrong with itself. It is begun anew once it is large.
	private static func log() -> FileHandle {
		let folder = FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Logs/Openarity")
		let file = folder.appending(path: "openarity.log")
		try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
		let size = (try? FileManager.default.attributesOfItem(atPath: file.path)[.size] as? Int) ?? nil
		if size == nil || size! > 1 << 20 { FileManager.default.createFile(atPath: file.path, contents: nil, attributes: [.posixPermissions: 0o600]) }
		guard let handle = try? FileHandle(forWritingTo: file) else { return .nullDevice }
		_ = try? handle.seekToEnd()
		return handle
	}
}
