import Foundation

/// Quitting is how the app ends as they quit it: at once, or with nothing on show while this Mac goes on with
/// what they wait for. The program beneath says which, and when something is to be seen again.
@MainActor
public final class Quitting {
	private let model: Model
	private let shows: (Bool) -> Void
	private let ends: () -> Void
	private var last: Left?
	private var asked = false
	private var waits: Task<Void, Never>?
	/// macOS slows down an app that shows nothing. This Mac may still fall asleep.
	private var awake: NSObjectProtocol?

	/// How long the program beneath has to say how it goes on, or the app ends.
	static var patience = Duration.seconds(5)

	public init(model: Model, shows: @escaping (Bool) -> Void, ends: @escaping () -> Void) {
		self.model = model
		self.shows = shows
		self.ends = ends
		follow()
	}

	public func quit() {
		guard model.core.shows.alone?.stays == true, model.core.does(Does(.leave)) else { return ends() }
		asked = true
		let answers = model.core.quiets
		waits?.cancel()
		waits = Task {
			try? await Task.sleep(for: Self.patience)
			// It may have gone quiet and come back before that was seen here.
			if !Task.isCancelled, asked, model.core.quiets == answers { ends() }
		}
	}

	/// They opened it, which it is already. It is whether nothing of it was on show.
	public func back() -> Bool {
		last == .quiet && model.core.does(Does(.back))
	}

	private func follow() {
		withObservationTracking { turns(model.core.shows.left, broken: model.core.broken) } onChange: { [weak self] in
			Task { @MainActor in self?.follow() }
		}
	}

	private func turns(_ now: Left?, broken: Bool) {
		if now == .over || broken && now == .quiet { return ends() } // nobody would see that it stopped
		guard now != last else { return }
		last = now
		asked = false
		waits?.cancel()
		if let awake { ProcessInfo.processInfo.endActivity(awake) }
		awake = now == .quiet ? ProcessInfo.processInfo.beginActivity(options: .userInitiatedAllowingIdleSystemSleep, reason: "It looks for what they wait for") : nil
		shows(now == nil)
	}
}
