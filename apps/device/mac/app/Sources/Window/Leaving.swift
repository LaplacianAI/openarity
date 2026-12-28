import AppKit

/// Leaving mutes it as they leave their Mac: it goes to sleep, its screen is locked, or
/// somebody else uses it. Whoever is in the room then is not heard. It stays muted until
/// they want it to hear them again.
@MainActor
public final class Leaving {
	private var told: [any NSObjectProtocol] = []

	/// macOS tells of the first two within an app, and of the last everywhere.
	public init(model: Model, work: NotificationCenter = NSWorkspace.shared.notificationCenter, all: NotificationCenter = DistributedNotificationCenter.default()) {
		for (center, name) in [(work, NSWorkspace.willSleepNotification), (work, NSWorkspace.sessionDidResignActiveNotification), (all, Notification.Name("com.apple.screenIsLocked"))] {
			told.append(center.addObserver(forName: name, object: nil, queue: .main) { _ in
				MainActor.assumeIsolated {
					if model.core.shows.voice?.on == true { model.core.does(Does(.hear, yes: false)) }
				}
			})
		}
	}
}
